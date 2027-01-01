package engine

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"kongtan/internal/crawler"
	"kongtan/internal/quake"
	"kongtan/internal/store"
)

// Engine 扫描引擎：任务执行（预检→余额预判→scroll 翻页→落库）、Key 池回退、余额本地预判、调度器。
type Engine struct {
	st      *store.Store
	clients map[string]crawler.Client // platform 名 → 客户端（"quake"/"fofa"）
	running sync.Map                  // taskID -> bool，防重复触发
	// 余额基准快照：keyID -> {balance, consumedSince}；进程内存，不入库
	creditMu   sync.Mutex
	creditBase map[int64]creditSnap
	rawDir     string // 原始响应归档目录（空 = 不归档）
}

type creditSnap struct {
	balance  int64 // 基准快照余额（credit+persistent_credit）
	consumed int64 // 快照后本地累计消耗（fetched_count 之和）
	ok       bool  // 快照是否有效
}

// New 装配引擎；clients 为平台客户端注册表（key = api_keys.platform 取值）。
// SetRawDir 设置原始响应归档目录（须在启动后、扫描前调用；空 = 不归档）。
func (e *Engine) SetRawDir(dir string) { e.rawDir = dir }

func New(st *store.Store, clients map[string]crawler.Client) *Engine {
	return &Engine{st: st, clients: clients, creditBase: map[int64]creditSnap{}}
}

// clientFor 按 Key 的 platform 取客户端；未知平台返回 nil。
func (e *Engine) clientFor(key store.APIKey) crawler.Client {
	return e.clients[strings.ToLower(key.Platform)]
}

// ---------- 余额预判（本地计算，不调接口） ----------

// refreshCreditBase 在 3 个低频基准点重取快照：Key 首次选用 / 回退确认 / Web 查余额。
func (e *Engine) refreshCreditBase(keyID int64, token, platform string) (int64, bool) {
	cli := e.clients[strings.ToLower(platform)]
	if cli == nil {
		return 0, false
	}
	info, err := cli.UserInfo(token)
	if err != nil {
		return 0, false
	}
	e.creditMu.Lock()
	e.creditBase[keyID] = creditSnap{balance: info.Total(), ok: true}
	e.creditMu.Unlock()
	return info.Total(), true
}

// estimatedBalance 预估剩余积分 = 基准快照 − 快照后本地累计消耗。
func (e *Engine) estimatedBalance(keyID int64) (int64, bool) {
	e.creditMu.Lock()
	defer e.creditMu.Unlock()
	snap, ok := e.creditBase[keyID]
	if !ok || !snap.ok {
		return 0, false
	}
	b := snap.balance - snap.consumed
	if b < 0 {
		b = 0
	}
	return b, true
}

// addLocalConsumed 每轮结束后累加本地消耗（同时刷新 used_credit 由 store 完成）。
func (e *Engine) addLocalConsumed(keyID int64, used int64) {
	e.creditMu.Lock()
	if snap, ok := e.creditBase[keyID]; ok && snap.ok {
		snap.consumed += used
		e.creditBase[keyID] = snap
	}
	e.creditMu.Unlock()
}

// invalidateCreditBase 回退确认判定 Key 不可用后清快照。
func (e *Engine) invalidateCreditBase(keyID int64) {
	e.creditMu.Lock()
	delete(e.creditBase, keyID)
	e.creditMu.Unlock()
}

// EnsureCreditBase 供 Web"查余额"透传后同步刷新快照（平台按 Key 的 platform 分发）。
func (e *Engine) EnsureCreditBase(keyID int64, token, platform string) (crawler.CreditInfo, error) {
	cli := e.clients[strings.ToLower(platform)]
	if cli == nil {
		return crawler.CreditInfo{}, fmt.Errorf("未知平台 %q", platform)
	}
	info, err := cli.UserInfo(token)
	if err != nil {
		return crawler.CreditInfo{}, err
	}
	e.creditMu.Lock()
	e.creditBase[keyID] = creditSnap{balance: info.Total(), ok: true}
	e.creditMu.Unlock()
	return info, nil
}

// ---------- 窗口换算 ----------

// windowFor 把 scan_policy.window_days 换算为 Quake start_time/end_time（UTC 空格格式）。
// windowDays 为 nil 时返回空串（全量，不传窗口参数）。
func windowFor(windowDays *int64) (string, string) {
	if windowDays == nil || *windowDays <= 0 {
		return "", ""
	}
	now := time.Now().UTC()
	end := now.Format("2006-01-02 15:04:05")
	start := now.AddDate(0, 0, -int(*windowDays)).Format("2006-01-02 15:04:05")
	return start, end
}

// ---------- 任务执行 ----------

type RunResult struct {
	TaskID    int64    `json:"task_id"`
	Domains   int      `json:"domains"`   // 本轮尝试的域名数
	Fetched   int      `json:"fetched"`   // 累计入库明细条数
	Succeeded int      `json:"succeeded"` // status=0 轮次
	Skipped   int      `json:"skipped"`   // 预检跳过（余额不足）
	Failed    int      `json:"failed"`    // status=2 轮次
	Oversize  []string `json:"oversize"`  // 触发超大域名提醒的域名
}

func (e *Engine) IsRunning(taskID int64) bool {
	_, ok := e.running.Load(taskID)
	return ok
}

// RunTask 手动触发一次扫描（§4.4）。groupID<=0 扫全库待查询。
func (e *Engine) RunTask(taskID int64, limit int) (*RunResult, error) {
	if e.IsRunning(taskID) {
		return nil, fmt.Errorf("执行中")
	}
	task, err := e.st.GetTask(taskID)
	if err != nil {
		return nil, err
	}
	e.running.Store(taskID, true)
	defer e.running.Delete(taskID)
	return e.run(task.GroupID, taskID, 0, limit)
}

// RunGroupPending 无任务维度的全量扫描（保留给调度一次性执行时按 task 的 group）。
func (e *Engine) run(groupID, taskID, scheduleID int64, limit int) (*RunResult, error) {
	res := &RunResult{TaskID: taskID, Oversize: []string{}}

	// 重新扫描重置语义：先检查组内待查询队列（排除黑名单后）——
	// 队列为空（组内全部已查询）才把整组 is_queried 归 0 触发下一轮重查；
	// 队列非空说明上轮扫描未完成，直接断点续跑，不重置已完成的域名。
	// last_query_time/platform 保留为上次查询留痕。
	if groupID > 0 {
		before, err := e.st.PendingDomains(groupID)
		if err != nil {
			return nil, err
		}
		if len(before) == 0 {
			n, err := e.st.ResetGroupQueried(groupID)
			if err != nil {
				return nil, err
			}
			if n > 0 {
				log.Printf("[engine] 重新扫描重置：组 %d 待查询队列为空，已重置 %d 个域名（is_queried→0）进入下一轮重查", groupID, n)
			}
		} else {
			log.Printf("[engine] 组 %d 待查询队列剩余 %d 个域名，断点续跑（不重置）", groupID, len(before))
		}
	}

	// §4.3 强制：每个 Key 的每轮扫描开始时从数据库现查待查询列表，绝不沿用内存旧列表
	pending, err := e.st.PendingDomains(groupID)
	if err != nil {
		return nil, err
	}
	res.Domains = len(pending)
	if len(pending) == 0 {
		return res, nil
	}

	keys, err := e.st.UsableKeys()
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		log.Printf("[engine] 任务 %d 无可用 Key，终止", taskID)
		return res, nil
	}

	ki := 0 // 当前 Key 索引
	for _, dom := range pending {
		// Key 池耗尽 → 终止
		if ki >= len(keys) {
			break
		}
		key := keys[ki]

		// 基准点①：Key 首次被选用时查余额快照（顺带拦截无效/baned Key）
		if _, has := func() (int64, bool) {
			return e.estimatedBalance(key.ID)
		}(); !has {
			if bal, ok := e.refreshCreditBase(key.ID, key.Token, key.Platform); ok {
				_ = bal
			} else {
				log.Printf("[engine] Key %d 余额查询失败，按未知处理照常查询", key.ID)
			}
		}

		herr := e.queryOneWithRetry(key, dom, taskID, scheduleID, limit, res)
		if herr == nil {
			continue // 正常完成或预检跳过，继续下一个域名
		}
		// 报错 → Key 回退：确认状态、换下一个 Key、重取待查询列表（强制规则）
		log.Printf("[engine] 域名 %s 用 Key %d 失败: %v，回退下一个 Key", dom.Domain, key.ID, herr)
		e.confirmFallback(key, herr)
		ki++
		if ki >= len(keys) {
			break
		}
		// 强制：换 Key 后重新从数据库获取待查询列表，过滤已完成的域名，从当前位置继续
		remaining, err := e.st.PendingDomains(groupID)
		if err != nil {
			return res, err
		}
		pending = remaining
		res.Domains = len(pending) + res.Fetched // 统计口径调整
		// 重新从队首遍历（队列已按优先级刷新，老队列里被查完的域名已不在）
		return e.loopPending(groupID, taskID, scheduleID, limit, res, ki)
	}
	return res, nil
}

// loopPending Key 回退后的续跑：重取列表后逐个查（同样在 Key 耗尽时终止）。
func (e *Engine) loopPending(groupID, taskID, scheduleID int64, limit int, res *RunResult, keyIdx int) (*RunResult, error) {
	for {
		keys, err := e.st.UsableKeys() // 重新取（used_credit 已累加，可能触发上限闸）
		if err != nil {
			return res, err
		}
		if keyIdx >= len(keys) {
			break
		}
		pending, err := e.st.PendingDomains(groupID) // 强制重取
		if err != nil {
			return res, err
		}
		if len(pending) == 0 {
			break
		}
		key := keys[keyIdx]
		moved := false
		for _, dom := range pending {
			if err := e.queryOneWithRetry(key, dom, taskID, scheduleID, limit, res); err == nil {
				continue
			}
			// 该 Key 失败 → 确认并切换
			log.Printf("[engine] 域名 %s 用 Key %d 失败: %v，回退", dom.Domain, key.ID, err)
			e.confirmFallback(key, err)
			keyIdx++
			moved = true
			break // 跳出域名循环，重取列表续跑
		}
		if !moved {
			// 当前 Key 把剩余域名全部处理完（成功或预检跳过）
			break
		}
	}
	return res, nil
}

// confirmFallback 回退确认（基准点②）：user/info 判定 Key 是否真的不可用。
func (e *Engine) confirmFallback(key store.APIKey, cause error) {
	cli := e.clientFor(key)
	if cli == nil {
		return
	}
	info, err := cli.UserInfo(key.Token)
	if err != nil {
		log.Printf("[engine] 回退确认: Key %d user/info 失败（%v），视为临时故障仅本轮跳过", key.ID, err)
		return
	}
	if info.Baned || info.Total() <= 0 {
		log.Printf("[engine] 回退确认: Key %d 不可用（baned=%v balance=%d）", key.ID, info.Baned, info.Total())
		e.invalidateCreditBase(key.ID)
	}
	_ = cause
}

// 临时错误重试参数：q3005 限速等，等待后用同一 Key 重试（不回退不终止）。
const (
	tempRetryMax  = 5               // 单域名最多重试次数
	tempRetryBase = 5 * time.Second // 首次退避 5s，指数 ×2（5/10/20/40/80s）
	tempRetryCap  = 2 * time.Minute // 单次等待上限
)

// queryOneWithRetry 对临时性错误（q3005 限速、5xx、网络超时）做指数退避重试；
// 退避期间限速器休息，Key 保持不变。非临时错误（积分不足、无效 Key）原样返回走 Key 回退。
func (e *Engine) queryOneWithRetry(key store.APIKey, dom store.Domain, taskID, scheduleID int64, limit int, res *RunResult) error {
	var lastErr error
	var reuseID int64
	for attempt := 0; attempt <= tempRetryMax; attempt++ {
		st, err := e.queryOne(key, dom, taskID, scheduleID, limit, res, reuseID)
		if err == nil {
			// 终局成功：按终局态计数（0 成功 / 2 积分不足跳过已在 queryOne 内计 Skipped）
			if st == 0 {
				res.Succeeded++
			}
			return nil
		}
		// Quake 专属分支（仅 quake 平台错误带 ErrCode；FOFA 错误不影响）：
		// ① q5xxx 服务端错误 → 视为临时，同 Key 退避重试（与 Key 无关，回退无益）
		// ② q3004/q3011/q3015/q3017/u3009/u3010 确定性错误 → 跳过该域名继续队列（不回退）
		// ③ 其余（Key 无效/积分不足等）→ 回退
		isTemp := crawler.IsTemporary(err) || quake.IsServerError(err)
		if !isTemp {
			if quake.IsFatalCode(err) {
				// 确定性错误：重试与回退均无用，跳过该域名
				res.Failed++
				lastErr = err
				break
			}
			res.Failed++ // 确定性失败（Key 故障/积分不足等）终局计数
			return err   // → 交给调用方回退
		}
		if reuseID == 0 {
			reuseID = e.lastHistoryID(dom.ID) // 记住首轮 history，重试复用
		}
		lastErr = err
		if attempt == tempRetryMax {
			break
		}
		wait := tempRetryBase << attempt // 5s, 10s, 20s, 40s, 80s
		if wait > tempRetryCap {
			wait = tempRetryCap
		}
		log.Printf("[engine] 域名 %s 遇临时错误（%v），%v 后第 %d 次重试（Key 不变）", dom.Domain, err, wait, attempt+1)
		select {
		case <-time.After(wait):
		}
	}
	res.Failed++ // 重试耗尽终局失败
	return fmt.Errorf("%w（重试 %d 次后仍失败）", lastErr, tempRetryMax)
}

// lastHistoryID 取域名最近一条查询轮次的 id（重试复用）。
func (e *Engine) lastHistoryID(domainID int64) int64 {
	var id int64
	_ = e.st.DB().QueryRow(`SELECT id FROM query_history WHERE domain_id = ? ORDER BY id DESC LIMIT 1`, domainID).Scan(&id)
	return id
}

// queryOne 单域名一轮完整查询：预检 → 余额预判 → scroll 翻页 → 落库。
// 返回 nil 表示本轮正常结束（成功/预检跳过/零命中），返回 error 表示该 Key 需回退。
func (e *Engine) queryOne(key store.APIKey, dom store.Domain, taskID, scheduleID int64, limit int, res *RunResult, reuseID int64) (int, error) {
	cli := e.clientFor(key)
	if cli == nil {
		return 2, fmt.Errorf("Key 平台 %q 无对应客户端", key.Platform)
	}
	policy, err := e.st.TaskPolicy(store.Task{ID: 0, GroupID: dom.GroupID, PolicyID: nil})
	if err != nil {
		return 2, err
	}
	_ = policy.Enabled // 策略停用不影响单轮（任务已显式触发）
	wStart, wEnd := windowFor(policy.WindowDays)

	// 写 history 起始行（historyID > 0 = 重试复用同轮次，不新开流水）
	var historyID int64
	if reuseID > 0 {
		historyID = reuseID
	} else {
		h := store.QueryHistory{
			DomainID: dom.ID, Platform: key.Platform, KeyID: &key.ID,
			FetchedCount: 0, NewCount: 0, Status: 1, StartedAt: store.Now(),
		}
		if taskID > 0 {
			h.TaskID = &taskID
		}
		if scheduleID > 0 {
			h.ScheduleID = &scheduleID
		}
		if wStart != "" {
			h.WindowStart, h.WindowEnd = &wStart, &wEnd
		}
		var herr error
		historyID, herr = e.createHistory(&h)
		if herr != nil {
			return 2, herr
		}
	}

	// 计数预检（每轮 scroll 前必做）
	cnt, cerr := cli.Count(key.Token, dom.Domain, wStart, wEnd, dom.AssetType)
	if cerr != nil {
		eerr := e.finishHistoryErr(historyID, cerr, 0) // Key 回退由调用方处理
		return 2, eerr
	}
	total := cnt.Total
	cost := total
	maxCap := int64(policy.MaxPages) * int64(policy.PageSize)
	if limit > 0 && int64(limit) < cost {
		cost = int64(limit)
	}
	if maxCap < cost {
		cost = maxCap
	}
	e.updateHistoryPrecheck(historyID, total, cost)

	// 预检分支 2：零命中 → 跳过 scroll，记成功
	if total == 0 {
		e.finalizeHistory(historyID, 0, 0, nil, nil, "预检零命中")
		if err := e.st.MarkQueried(dom.ID, key.Platform); err != nil {
			return 0, err
		}
		res.Succeeded++
		return 0, nil
	}

	// max_credit 预检拦截（方案定稿：预检阶段判断，run/loopPending 循环不改，允许轻微超限）
	// 预估消耗 cost 会把 used_credit 推过 max_credit 时 → 跳过该域名，留待下个周期
	if key.MaxCredit != nil && *key.MaxCredit >= 0 {
		after := key.UsedCredit + cost // 本轮预估消耗后的累计
		if after > *key.MaxCredit {
			msg := fmt.Sprintf("积分上限已跳过（已耗 %d + 预估 %d > 上限 %d），留待下个周期", key.UsedCredit, cost, *key.MaxCredit)
			e.finalizeHistory(historyID, 0, 0, &msg, nil, "")
			res.Skipped++
			return 2, nil
		}
	}

	// 余额预判（本地计算）+ max_credit 两分支终裁
	bal, balOK := e.estimatedBalance(key.ID)
	if balOK && cost > bal {
		maxCredit := int64(-1) // -1 = 不限制
		if key.MaxCredit != nil {
			maxCredit = *key.MaxCredit
		}
		if cost > maxCredit || maxCredit < 0 {
			// 超大域名：当正常情况照查，提醒优化查询内容（max_credit=NULL 时不提醒）
			if key.MaxCredit != nil {
				remark := fmt.Sprintf("域名过大：预估消耗 %d 超过 Key 积分上限 %d，单周期无法完整覆盖，建议拆分时间窗（window_days）或拆分域名", cost, maxCredit)
				e.setRemark(historyID, remark)
				res.Oversize = append(res.Oversize, dom.Domain)
			}
			log.Printf("[engine] 域名 %s 预估消耗 %d 超过余额/上限，照查", dom.Domain, cost)
		} else {
			// 其他情况：跳过该域名，留待积分充足
			msg := fmt.Sprintf("积分不足已跳过（预估 %d ≤ 上限 %d，剩余 %d）", cost, maxCredit, bal)
			e.finalizeHistory(historyID, 0, 0, &msg, nil, "")
			res.Skipped++
			return 2, nil
		}
	}

	// scroll 深度查询（控制流对齐 fetch_all：达 limit 停 / records 空停 / 无游标停 / max_pages 兜底）
	fetched := 0
	ferr := error(nil)
	nextToken := ""
	var rawRecords []json.RawMessage // 原始响应累积（归档用；保留平台原始形态）
pageLoop:
	for page := 1; page <= policy.MaxPages; page++ {
		pageSize := policy.PageSize
		if limit > 0 && limit < pageSize {
			pageSize = limit
		}
		if limit > 0 {
			remaining := limit - fetched
			if remaining > 0 && remaining < pageSize {
				pageSize = remaining // 最后一页收缩 size，不多拉
			}
		}
		var sp crawler.PageResult
		if nextToken == "" {
			sp, err = cli.ScrollFirst(key.Token, dom.Domain, pageSize, wStart, wEnd, limit, dom.AssetType)
		} else {
			sp, err = cli.ScrollNext(key.Token, dom.Domain, pageSize, wStart, wEnd, limit, nextToken, dom.AssetType)
		}
		if err != nil {
			ferr = err
			break pageLoop
		}
		take := len(sp.Records)
		if limit > 0 {
			if remaining := limit - fetched; remaining < take {
				take = remaining
			}
		}
		for i, rec := range sp.Records[:take] {
			if _, uerr := e.st.InsertResult(dom.ID, historyID, rec); uerr != nil {
				log.Printf("[engine] 插入明细失败: %v", uerr)
			}
			if i < len(sp.Raw) && len(sp.Raw[i]) > 0 {
				rawRecords = append(rawRecords, sp.Raw[i])
			}
			fetched++
		}
		// 停止判定（顺序照 demo）：达 limit → 停；records 为空 → 末页正常完成
		if limit > 0 && fetched >= limit {
			break pageLoop
		}
		if len(sp.Records) == 0 {
			break pageLoop
		}
		nextToken = sp.NextToken
		if nextToken == "" {
			break pageLoop // 无游标即无下一页
		}
	}

	// 收尾
	status := 0
	var errMsg *string
	var remark *string
	switch {
	case ferr != nil && fetched == 0:
		status = 2
		m := ferr.Error()
		errMsg = &m
	case ferr != nil:
		status = 1
		m := ferr.Error()
		errMsg = &m
	case fetched == 0 && total > 0:
		// 矛盾轮次：预检命中 N 条但 scroll 一条未返回。
		// 常见原因：平台数据刷新/合并导致 search 与 scroll 口径差异、限速扣减配额返回空页。
		status = 1
		m := fmt.Sprintf("预检命中 %d 条但 scroll 未返回任何记录（平台数据刷新差异或限速扣减），本轮计 0 拉取，建议重扫", total)
		errMsg = &m
	case fetched >= policy.MaxPages*policy.PageSize:
		status = 1
		m := fmt.Sprintf("达到 max_pages 上限 %d", policy.MaxPages)
		errMsg = &m
	case limit > 0 && fetched >= limit:
		status = 1
		m := fmt.Sprintf("达到单轮 limit %d", limit)
		errMsg = &m
	}
	// 超大域名提醒文案已在预检阶段写入 remark
	if remark != nil {
		e.setRemark(historyID, *remark)
	}
	e.finalizeHistory(historyID, fetched, fetched, errMsg, &status, "")
	if ferr == nil {
		// cost 修正为实取条数（真实计费量）；预检预估值仅是 reported_total 对账基准
		_ = e.st.UpdateHistoryCost(historyID, int64(fetched))
	}
	// 原始响应归档：只要发起过 scroll 且未报错就归档（含空 data 轮次——
	// "命中 N 拉取 0"这类矛盾轮次恰恰最需要原始响应排查）
	if ferr == nil {
		e.archiveRaw(historyID, key.Platform, dom.Domain, rawRecords)
		// link 资源线索入库（仅 Quake 有 service.http.link 结构；FOFA 无此结构跳过）
		if key.Platform == "quake" && len(rawRecords) > 0 {
			e.upsertLinkResources(dom.ID, historyID, dom.Domain, rawRecords)
		}
	}
	_ = remark
	if status == 0 || status == 1 && fetched > 0 {
		if uerr := e.st.MarkQueried(dom.ID, key.Platform); uerr != nil {
			log.Printf("[engine] MarkQueried 域名 %d 失败: %v", dom.ID, uerr)
		}
	}
	// res 计数由 queryOneWithRetry 终局统一处理（重试中间态不计数）
	res.Fetched += fetched
	// 积分上限硬闸：used_credit += fetched（实取条数即真实计费量）
	if ferr == nil && fetched > 0 {
		_ = e.st.AddUsedCredit(key.ID, int64(fetched))
		e.addLocalConsumed(key.ID, int64(fetched))
	}
	// scroll 报错 → 通知调用方走 Key 回退
	if ferr != nil {
		return status, ferr
	}
	return status, nil
}

func containsSkip(s string) bool { return true } // 占位：跳过计数由调用点直接判断

// insertRecord 统一明细插入入口：url 多值（list 拆行）由各平台适配器产出多条 QueryResult。
func (e *Engine) insertRecord(domainID, historyID int64, rec store.QueryResult) {
	if _, err := e.st.InsertResult(domainID, historyID, rec); err != nil {
		log.Printf("[engine] 插入明细失败: %v", err)
	}
}
