package handler

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"fmt"
	"strconv"
	"strings"
	"time"

	"kongtan/internal/api"
	"kongtan/internal/crawler"
	"kongtan/internal/engine"
	"kongtan/internal/store"
)

// Handler 聚合所有依赖。
type Handler struct {
	ST     *store.Store
	ENG    *engine.Engine
	RawDir string // 原始归档目录（与 engine.rawDir 一致）
}

func New(st *store.Store, eng *engine.Engine, rawDir string) *Handler {
	return &Handler{ST: st, ENG: eng, RawDir: rawDir}
}

func (h *Handler) decode(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

// ---------- 概览 / 组 ----------

func (h *Handler) Overview(w http.ResponseWriter, r *http.Request) {
	o, err := h.ST.Overview()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, o)
}

func (h *Handler) ListGroups(w http.ResponseWriter, r *http.Request) {
	gs, err := h.ST.ListGroups()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": gs, "total": len(gs)})
}

func (h *Handler) CreateGroup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if err := h.decode(r, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 name")
		return
	}
	g, existing, err := h.ST.CreateGroup(body.Name, body.Description)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"group": g, "existing": existing})
}

func (h *Handler) DeleteGroup(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteGroup(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

// ---------- 域名 ----------

func domainFilter(r *http.Request) store.DomainFilter {
	q := r.URL.Query()
	f := store.DomainFilter{Q: q.Get("q")}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	f.Queried = api.IntPtr(q, "queried")
	f.Priority = api.IntPtr(q, "priority")
	return f
}

func (h *Handler) ListDomains(w http.ResponseWriter, r *http.Request) {
	items, total, err := h.ST.ListDomains(domainFilter(r), api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

func (h *Handler) AddDomains(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GroupID int64    `json:"group_id"` // 可选：CSV 无 group 列时的默认组
		Inputs  []string `json:"inputs"`   // 纯域名列表（每行一条）或 CSV 行（首行可为表头）
	}
	if err := h.decode(r, &body); err != nil || len(body.Inputs) == 0 {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 inputs（每行一条域名或 CSV 行）")
		return
	}
	rows, perr := parseImportRows(body.Inputs)
	if perr != nil {
		api.Fail(w, http.StatusBadRequest, perr.Error())
		return
	}
	source := "web"
	added, dup, rejected, groupsCreated, err := h.ST.ImportDomains(body.GroupID, rows, source)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{
		"added": added, "duplicates": dup, "rejected": rejected,
		"groups_created": groupsCreated,
	})
}

// parseImportRows 解析导入文本行：兼容纯域名（每行一条）与 CSV（domain,group,priority）。
// `#` 开头视为说明行跳过；首行若含表头关键词也跳过；priority 支持 高/中/低 或 2/1/0。
// isHeaderLine 判断是否表头行：domain 与 group/priority（或中文表头）同时出现。
func isHeaderLine(line string) bool {
	lower := strings.ToLower(line)
	hasDomain := strings.Contains(lower, "domain") || strings.Contains(line, "域名")
	hasMeta := strings.Contains(lower, "group") || strings.Contains(lower, "priority") ||
		strings.Contains(line, "组") || strings.Contains(line, "优先级")
	return hasDomain && hasMeta
}

func parseImportRows(lines []string) ([]store.ImportRow, error) {
	rows := []store.ImportRow{}
	for i, raw := range lines {
		// 去除 UTF-8 BOM（Windows 记事本/Excel）与 CRLF 换行残留
		raw = strings.TrimPrefix(raw, "\ufeff")
		raw = strings.TrimSuffix(raw, "\r")
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// 表头行：任意位置出现"domain/group/priority"组合的逗号行都跳过（说明行可能占掉首行）
		if isHeaderLine(line) {
			continue
		}
		// CSV：含逗号 → domain,group,priority[,其余列忽略]
		if strings.Contains(line, ",") {
			if isHeaderLine(line) {
				continue
			}
			parts := strings.Split(line, ",")
			dom := strings.TrimSpace(parts[0])
			group := ""
			if len(parts) > 1 {
				group = strings.TrimSpace(parts[1])
			}
			var prio *int
			if len(parts) > 2 {
				p, present, perr := store.ParsePriority(parts[2])
				if perr != nil {
					return nil, fmt.Errorf("第 %d 行 %v", i+1, perr)
				}
				if present {
					prio = &p
				}
			}
			rows = append(rows, store.ImportRow{Domain: dom, Group: group, Priority: prio})
			continue
		}
		rows = append(rows, store.ImportRow{Domain: line})
	}
	return rows, nil
}

// ImportTemplate 下载导入 CSV 模板（含填写说明注释行）。
func (h *Handler) ImportTemplate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="domains-import-template.csv"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF}) // BOM
	lines := []string{
		"# 空探 · 域名批量导入模板",
		"# 说明：",
		"#   1. domain（必填）：域名；支持直接粘贴 URL/带端口形式，自动规范化；IP 地址会被拒绝",
		"#   2. group（可选）：域名组名；不存在会自动创建；留空则使用页面选择的默认组",
		"#   3. priority（可选）：查询优先级，填 高 / 中 / 低（或 2 / 1 / 0）；留空默认 中；高优先级最先查询",
		"#   4. 以 # 开头的行与表头行会被自动跳过；只需 domain 列时可直接每行粘贴一个域名",
		"#",
		"domain,group,priority",
		"example.com,红队靶场,高",
		"www.example.com,红队靶场,",
		"api.example.org,蓝队资产,低",
	}
	for _, ln := range lines {
		_, _ = w.Write([]byte(ln + "\n"))
	}
}

func (h *Handler) PatchDomain(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		GroupID  *int64 `json:"group_id"`
		Priority *int   `json:"priority"`
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if body.Priority != nil && (*body.Priority < 0 || *body.Priority > 2) {
		api.Fail(w, http.StatusBadRequest, "priority 取值 0/1/2")
		return
	}
	if err := h.ST.UpdateDomain(id, body.GroupID, body.Priority); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

// BatchDomains 批量操作选中域名（§5.1 域名管理批量功能）。
// body: { op: "set_priority"|"move_group"|"delete"|"blacklist", ids: [..], group_id?, priority? }
func (h *Handler) BatchDomains(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Op       string  `json:"op"`
		IDs      []int64 `json:"ids"`
		GroupID  *int64  `json:"group_id"`
		Priority *int    `json:"priority"`
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if len(body.IDs) == 0 {
		api.Fail(w, http.StatusBadRequest, "未选择任何域名")
		return
	}
	if body.Priority != nil && (*body.Priority < 0 || *body.Priority > 2) {
		api.Fail(w, http.StatusBadRequest, "priority 取值 0/1/2")
		return
	}
	op := store.BatchOp(body.Op)
	if op == store.BatchMoveGroup && body.GroupID == nil {
		api.Fail(w, http.StatusBadRequest, "缺少 group_id")
		return
	}
	ok, failed, err := h.ST.BatchDomains(op, body.IDs, body.GroupID, body.Priority)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"ok_count": ok, "failed": failed})
}

func (h *Handler) DeleteDomain(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteDomain(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

// ---------- 查询结果 / 历史 ----------

func resultFilter(r *http.Request) store.ResultFilter {
	q := r.URL.Query()
	f := store.ResultFilter{
		IP:       q.Get("ip"),
		Service:  q.Get("service"),
		Title:    q.Get("title"),
		Licence:  q.Get("licence"),
		Country:  q.Get("country"),
		Province: q.Get("province"),
		Keyword:  q.Get("q"),
		From:     q.Get("from"),
		To:       q.Get("to"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	if v := api.Int64Ptr(q, "domain_id"); v != nil {
		f.DomainID = *v
	}
	if v := api.Int64Ptr(q, "history_id"); v != nil {
		f.HistoryID = *v
	}
	if v := api.Int64Ptr(q, "port"); v != nil {
		f.Port = v
	}
	if v := api.Int64Ptr(q, "status_code"); v != nil {
		f.StatusCode = v
	}
	return f
}

func (h *Handler) ListResults(w http.ResponseWriter, r *http.Request) {
	items, total, err := h.ST.ListResults(resultFilter(r), api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

func historyFilter(r *http.Request) store.HistoryFilter {
	q := r.URL.Query()
	f := store.HistoryFilter{
		Platform: q.Get("platform"),
		ErrorKw:  q.Get("error_kw"),
		Keyword:  q.Get("q"),
		From:     q.Get("from"),
		To:       q.Get("to"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	if v := api.Int64Ptr(q, "domain_id"); v != nil {
		f.DomainID = *v
	}
	if v := api.Int64Ptr(q, "key_id"); v != nil {
		f.KeyID = v
	}
	if v := api.IntPtr(q, "status"); v != nil {
		f.Status = v
	}
	return f
}

func (h *Handler) ListHistory(w http.ResponseWriter, r *http.Request) {
	items, total, err := h.ST.ListHistory(historyFilter(r), api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

// ListAssets 资产视图：URL 归一化去重（仅去尾斜杠），每资产最新一轮明细。
func (h *Handler) ListAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AssetFilter{
		Domain:  q.Get("domain"),
		Keyword: q.Get("q"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	items, total, err := h.ST.ListAssets(f, api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

// GetMCPConfig MCP 配置查看（含客户端接入 JSON）。
func (h *Handler) GetMCPConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.ST.GetOrCreateMCPConfig()
	if err != nil {
		api.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	hostAddr := r.Host
	url := scheme + "://" + hostAddr + "/mcp"
	accessJSON := map[string]any{
		"mcp": map[string]any{
			"servers": map[string]any{
				"kongtan": map[string]any{
					"headers": map[string]any{"Authorization": "Bearer " + cfg.Token},
					"type":    "http",
					"url":     url,
				},
			},
		},
	}
	api.OK(w, map[string]any{"token": cfg.Token, "url": url, "access_json": accessJSON, "updated_at": cfg.UpdatedAt})
}

// ResetMCPToken 重置 MCP token。
func (h *Handler) ResetMCPToken(w http.ResponseWriter, r *http.Request) {
	cfg, err := h.ST.ResetMCPToken()
	if err != nil {
		api.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	api.OK(w, map[string]any{"token": cfg.Token, "updated_at": cfg.UpdatedAt})
}

// ListOtherAssets 其他资产列表。
func (h *Handler) ListOtherAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var groupID int64
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		groupID = *v
	}
	items, total, err := h.ST.ListOtherAssets(groupID, q.Get("q"), api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

// AddOtherAssets 人工录入/导入其他资产（纯网址，每行一条；返回新增/重复/拒绝明细）。
func (h *Handler) AddOtherAssets(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GroupID int64    `json:"group_id"`
		Inputs  []string `json:"inputs"`
	}
	if err := h.decode(r, &body); err != nil || body.GroupID <= 0 || len(body.Inputs) == 0 {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 group_id 与 inputs")
		return
	}
	added, dup, rejected, err := h.ST.ImportOtherAssets(body.GroupID, body.Inputs, true)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"added": added, "duplicates": dup, "rejected": rejected})
}

// DeleteOtherAsset 删除一条其他资产。
func (h *Handler) DeleteOtherAsset(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteOtherAsset(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

// BatchDeleteOtherAssets 批量删除其他资产。
func (h *Handler) BatchDeleteOtherAssets(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := h.decode(r, &body); err != nil || len(body.IDs) == 0 {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 ids")
		return
	}
	ok, failed, err := h.ST.BatchDeleteOtherAssets(body.IDs)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"ok_count": ok, "failed": failed})
}

// ExportOtherAssets 导出其他资产 CSV（同筛选参数）。
func (h *Handler) ExportOtherAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var groupID int64
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		groupID = *v
	}
	items, _, err := h.ST.ListOtherAssets(groupID, q.Get("q"), store.Page{Limit: 100000, Offset: 0})
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="other-assets-%s.csv"`, time.Now().UTC().Format("20060102-150405")))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_ = cw.Write([]string{"group_name", "url", "host", "first_seen", "last_seen"})
	for _, x := range items {
		_ = cw.Write([]string{x.GroupName, x.URL, x.Host, x.FirstSeen, x.LastSeen})
	}
	cw.Flush()
}

// ListLinks 资源线索视图（link_resources）。
func (h *Handler) ListLinks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LinkFilter{
		Category: q.Get("category"),
		Keyword:  q.Get("q"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	if v, ok := q["inner"]; ok && len(v) > 0 {
		if v[0] == "null" {
			innerNull := -1 // -1 = IS NULL
			f.Inner = &innerNull
		} else if iv, err := strconv.Atoi(v[0]); err == nil {
			f.Inner = &iv
		}
	}
	items, total, err := h.ST.ListLinks(f, api.PageParams(r))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": total})
}

// BatchDeleteLinks 批量删除资源线索。
func (h *Handler) BatchDeleteLinks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if err := h.decode(r, &body); err != nil || len(body.IDs) == 0 {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 ids")
		return
	}
	ok, failed, err := h.ST.BatchDeleteLinks(body.IDs)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"ok_count": ok, "failed": failed})
}

// ExportLinks 导出资源线索 CSV（同列表筛选参数，按列表排序）。
func (h *Handler) ExportLinks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.LinkFilter{
		Category: q.Get("category"),
		Keyword:  q.Get("q"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	if v := api.IntPtr(q, "inner"); v != nil {
		f.Inner = v
	}
	items, _, err := h.ST.ListLinks(f, store.Page{Limit: 100000, Offset: 0})
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="links-%s.csv"`, time.Now().UTC().Format("20060102-150405")))
	w.WriteHeader(http.StatusOK)
	cw := csv.NewWriter(w)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	_ = cw.Write([]string{"group_name", "domain", "source_url", "category", "url", "is_inner", "first_seen", "last_seen"})
	for _, x := range items {
		inner := ""
		if x.IsInner != nil {
			inner = strconv.Itoa(*x.IsInner)
		}
		_ = cw.Write([]string{x.GroupName, x.Domain, deref(x.SourceURL), x.Category, x.URL, inner, x.FirstSeen, x.LastSeen})
	}
	cw.Flush()
}

// ExportAssets 导出资产视图（URL 归一化去重后）CSV，同列表筛选参数。
func (h *Handler) ExportAssets(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.AssetFilter{
		Domain:  q.Get("domain"),
		Keyword: q.Get("q"),
	}
	if v := api.Int64Ptr(q, "group_id"); v != nil {
		f.GroupID = *v
	}
	rows := make(chan []string, 64)
	go func() {
		defer close(rows)
		const batch = 500
		for offset := 0; ; offset += batch {
			items, _, err := h.ST.ListAssets(f, store.Page{Limit: batch, Offset: offset})
			if err != nil || len(items) == 0 {
				return
			}
			for _, x := range items {
				rows <- []string{x.GroupName, x.Domain, deref(x.URL), deref(x.Host), deref(x.Title),
					derefI(x.StatusCode), deref(x.Licence), deref(x.Unit), deref(x.IP),
					derefI(x.Port), deref(x.ServiceName), x.LastSeen}
			}
			if len(items) < batch {
				return
			}
		}
	}()
	writeCSV(w, r, "assets",
		[]string{"group_name", "domain", "url", "host", "title", "status_code", "licence", "unit", "ip", "port", "service_name", "last_seen"}, rows)
}

// ---------- CSV 导出（§5.3：当前筛选下全部匹配行，流式） ----------

func (h *Handler) ExportDomains(w http.ResponseWriter, r *http.Request) {
	f := domainFilter(r)
	rows := make(chan []string, 64)
	go func() {
		defer close(rows)
		const batch = 500
		for offset := 0; ; offset += batch {
			items, _, err := h.ST.ListDomains(f, store.Page{Limit: batch, Offset: offset})
			if err != nil || len(items) == 0 {
				return
			}
			for _, d := range items {
				lqt, lqp := "", ""
				if d.LastQueryTime != nil {
					lqt = *d.LastQueryTime
				}
				if d.LastQueryPlatform != nil {
					lqp = *d.LastQueryPlatform
				}
				rows <- []string{strconv.FormatInt(d.ID, 10), d.Domain, d.GroupName, d.Source,
					strconv.Itoa(d.Priority), strconv.Itoa(d.IsQueried), lqt, lqp, d.CreatedAt}
			}
			if len(items) < batch {
				return
			}
		}
	}()
	writeCSV(w, r, "domains",
		[]string{"id", "domain", "group", "source", "priority", "is_queried", "last_query_time", "last_query_platform", "created_at"}, rows)
}

func (h *Handler) ExportResults(w http.ResponseWriter, r *http.Request) {
	f := resultFilter(r)
	rows := make(chan []string, 64)
	go func() {
		defer close(rows)
		const batch = 500
		for offset := 0; ; offset += batch {
			items, _, err := h.ST.ListResults(f, store.Page{Limit: batch, Offset: offset})
			if err != nil || len(items) == 0 {
				return
			}
			for _, x := range items {
				rows <- []string{strconv.FormatInt(x.ID, 10), x.DomainName, deref(x.URL), deref(x.Host), deref(x.IP),
					derefI(x.Port), deref(x.ServiceName), derefI(x.StatusCode), deref(x.Title),
					deref(x.Licence), deref(x.Unit), deref(x.CountryCN), deref(x.ProvinceCN), x.CreatedAt}
			}
			if len(items) < batch {
				return
			}
		}
	}()
	writeCSV(w, r, "results",
		[]string{"id", "domain", "url", "host", "ip", "port", "service_name", "status_code", "title", "licence", "unit", "country", "province", "created_at"}, rows)
}

func (h *Handler) ExportHistory(w http.ResponseWriter, r *http.Request) {
	f := historyFilter(r)
	rows := make(chan []string, 64)
	go func() {
		defer close(rows)
		const batch = 500
		for offset := 0; ; offset += batch {
			items, _, err := h.ST.ListHistory(f, store.Page{Limit: batch, Offset: offset})
			if err != nil || len(items) == 0 {
				return
			}
			for _, x := range items {
				rows <- []string{strconv.FormatInt(x.ID, 10), x.DomainName, x.Platform, derefI(x.KeyID),
					deref(x.WindowStart), deref(x.WindowEnd), derefI(x.ReportedTotal),
					strconv.Itoa(x.FetchedCount), strconv.Itoa(x.NewCount), derefI(x.Cost),
					strconv.Itoa(x.Status), deref(x.Error), x.StartedAt, deref(x.FinishedAt), deref(x.Remark)}
			}
			if len(items) < batch {
				return
			}
		}
	}()
	writeCSV(w, r, "history",
		[]string{"id", "domain", "platform", "key_id", "window_start", "window_end", "reported_total",
			"fetched_count", "new_count", "cost", "status", "error", "started_at", "finished_at", "remark"}, rows)
}

func (h *Handler) ExportBlacklist(w http.ResponseWriter, r *http.Request) {
	items, err := h.ST.ListBlacklist(r.URL.Query().Get("q"))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	rows := make(chan []string, 64)
	go func() {
		defer close(rows)
		for _, b := range items {
			rows <- []string{strconv.FormatInt(b.ID, 10), b.Value, b.CreatedAt}
		}
	}()
	writeCSV(w, r, "blacklist", []string{"id", "value", "created_at"}, rows)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefI(n *int64) string {
	if n == nil {
		return ""
	}
	return strconv.FormatInt(*n, 10)
}

// ---------- API Key ----------

func (h *Handler) ListKeys(w http.ResponseWriter, r *http.Request) {
	ks, err := h.ST.ListKeys()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": ks, "total": len(ks)})
}

func (h *Handler) CreateKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		Token     string `json:"token"`
		Platform  string `json:"platform"`
		SortOrder *int   `json:"sort_order"`
		Enabled   *int   `json:"enabled"`
		MaxCredit *int64 `json:"max_credit"`
	}
	if err := h.decode(r, &body); err != nil || strings.TrimSpace(body.Token) == "" {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 name/token")
		return
	}
	platform := body.Platform
	if platform == "" {
		platform = "quake"
	}
	so := 0
	if body.SortOrder != nil {
		so = *body.SortOrder
	}
	en := 1
	if body.Enabled != nil {
		en = *body.Enabled
	}
	k, err := h.ST.CreateKey(body.Name, strings.TrimSpace(body.Token), platform, so, en, body.MaxCredit)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	// 保存后自动校验一次并抓取初始余额（无效 Key 立即提示，余额刷新本地快照）
	var creditValid bool
	var credit any
	if info, cerr := h.ENG.EnsureCreditBase(k.ID, k.Token, k.Platform); cerr == nil {
		creditValid = true
		credit = info
	}
	api.OK(w, map[string]any{"key": k, "credit_valid": creditValid, "credit": credit})
}

func (h *Handler) PatchKey(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Name      *string `json:"name"`
		Platform  *string `json:"platform"`
		Token     *string `json:"token"` // 可选：更换密钥（空串忽略）
		SortOrder *int    `json:"sort_order"`
		Enabled   *int    `json:"enabled"`
		MaxCredit **int64 `json:"max_credit"` // 双指针支持置 NULL
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if err := h.ST.UpdateKey(id, body.Name, body.Platform, body.Token, body.SortOrder, body.Enabled, body.MaxCredit); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

func (h *Handler) DeleteKey(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteKey(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

func (h *Handler) ResetUsedCredit(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.ResetUsedCredit(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

func (h *Handler) KeyCreditOne(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	keys, err := h.ST.ListKeys()
	if err != nil {
		api.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, k := range keys {
		if k.ID == id {
			info, qerr := h.ENG.EnsureCreditBase(k.ID, k.Token, k.Platform) // Web 查余额 = 基准点③
			if qerr != nil {
				api.Fail(w, http.StatusBadGateway, "余额查询失败: "+qerr.Error())
				return
			}
			api.OK(w, info)
			return
		}
	}
	api.Fail(w, http.StatusNotFound, "Key 不存在")
}

func (h *Handler) KeyCreditAll(w http.ResponseWriter, r *http.Request) {
	keys, err := h.ST.UsableKeys()
	if err != nil {
		api.Fail(w, http.StatusInternalServerError, err.Error())
		return
	}
	type one struct {
		ID     int64               `json:"id"`
		Name   string              `json:"name"`
		Valid  bool                `json:"valid"`
		Error  string              `json:"error,omitempty"`
		Credit *crawler.CreditInfo `json:"credit,omitempty"`
	}
	out := []one{}
	for _, k := range keys {
		o := one{ID: k.ID, Name: k.Name}
		if info, qerr := h.ENG.EnsureCreditBase(k.ID, k.Token, k.Platform); qerr == nil {
			o.Valid = true
			o.Credit = &info
		} else {
			o.Error = qerr.Error()
		}
		out = append(out, o)
	}
	api.OK(w, map[string]any{"items": out, "total": len(out)})
}

// ---------- 黑名单 ----------

func (h *Handler) ListBlacklist(w http.ResponseWriter, r *http.Request) {
	items, err := h.ST.ListBlacklist(r.URL.Query().Get("q"))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": len(items)})
}

func (h *Handler) AddBlacklist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Value string `json:"value"`
	}
	if err := h.decode(r, &body); err != nil || strings.TrimSpace(body.Value) == "" {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 value")
		return
	}
	b, existing, err := h.ST.AddBlacklist(strings.TrimSpace(body.Value))
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"item": b, "existing": existing})
}

func (h *Handler) DeleteBlacklist(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteBlacklist(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

// DownloadHistoryRaw 下载某轮查询的原始响应归档（.json.gz，流式透传）。
func (h *Handler) DownloadHistoryRaw(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	hist, err := h.ST.GetHistoryRaw(id)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	if hist.RawPath == nil || *hist.RawPath == "" {
		api.Fail(w, http.StatusNotFound, "该轮次无原始响应归档")
		return
	}
	full := filepath.Join(h.RawDir, filepath.FromSlash(*hist.RawPath))
	// 防路径穿越：确保解析后仍在 RawDir 内
	if !strings.HasPrefix(filepath.Clean(full), filepath.Clean(h.RawDir)+string(os.PathSeparator)) {
		api.Fail(w, http.StatusBadRequest, "非法归档路径")
		return
	}
	f, err := os.Open(full)
	if err != nil {
		api.Fail(w, http.StatusNotFound, "归档文件不存在（可能已被保留策略清理）")
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf(`attachment; filename="%s-%s-%d.json.gz"`, hist.Platform, sanitize(hist.DomainName), hist.ID))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, f)
}

func sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteRune('_')
		}
	}
	if b.Len() == 0 {
		return "_"
	}
	return b.String()
}

// BatchBlacklist 批量操作黑名单：op=delete（解除）。
func (h *Handler) BatchBlacklist(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Op  string  `json:"op"`
		IDs []int64 `json:"ids"`
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if len(body.IDs) == 0 {
		api.Fail(w, http.StatusBadRequest, "未选择任何条目")
		return
	}
	switch body.Op {
	case "delete":
		ok, failed, err := h.ST.BatchDeleteBlacklist(body.IDs)
		if err != nil {
			st, msg := api.ErrStatus(err)
			api.Fail(w, st, msg)
			return
		}
		api.OK(w, map[string]any{"ok_count": ok, "failed": failed})
	default:
		api.Fail(w, http.StatusBadRequest, "未知操作 "+body.Op)
	}
}

// ClearBlacklist 清空黑名单（危险，需确认）。
func (h *Handler) ClearBlacklist(w http.ResponseWriter, r *http.Request) {
	n, err := h.ST.ClearBlacklist()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"deleted": n})
}

// ---------- 扫描策略 ----------

func (h *Handler) GetPolicy(w http.ResponseWriter, r *http.Request) {
	p, err := h.ST.GetPolicy()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, p)
}

func (h *Handler) PatchPolicy(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		WindowDays **int64 `json:"window_days"` // 双指针支持置 NULL（全量）
		PageSize   *int    `json:"page_size"`
		MaxPages   *int    `json:"max_pages"`
		Enabled    *int    `json:"enabled"`
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if body.WindowDays != nil && *body.WindowDays != nil && **body.WindowDays < 0 {
		api.Fail(w, http.StatusBadRequest, "window_days ≥ 0")
		return
	}
	if body.PageSize != nil && *body.PageSize < 1 {
		api.Fail(w, http.StatusBadRequest, "page_size ≥ 1")
		return
	}
	if body.MaxPages != nil && *body.MaxPages < 1 {
		api.Fail(w, http.StatusBadRequest, "max_pages ≥ 1")
		return
	}
	var wd *int64
	if body.WindowDays != nil {
		wd = *body.WindowDays
	}
	if err := h.ST.UpdatePolicy(id, wd, body.PageSize, body.MaxPages, body.Enabled); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	p, _ := h.ST.GetPolicy()
	api.OK(w, p)
}

// ---------- 任务与调度 ----------

func (h *Handler) ListTasks(w http.ResponseWriter, r *http.Request) {
	ts, err := h.ST.ListTasks()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": ts, "total": len(ts)})
}

func (h *Handler) CreateTask(w http.ResponseWriter, r *http.Request) {
	var body struct {
		GroupID  int64  `json:"group_id"`
		PolicyID *int64 `json:"policy_id"`
	}
	if err := h.decode(r, &body); err != nil || body.GroupID <= 0 {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 group_id")
		return
	}
	t, err := h.ST.CreateTask(body.GroupID, body.PolicyID)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, t)
}

func (h *Handler) DeleteTask(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteTask(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}

func (h *Handler) RunTask(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		Limit int `json:"limit"` // 可选单轮拉取上限（0=不限）
	}
	_ = h.decode(r, &body) // body 可省略
	res, err := h.ENG.RunTask(id, body.Limit)
	if err != nil {
		if err.Error() == "执行中" {
			api.Fail(w, http.StatusConflict, "执行中")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			api.Fail(w, http.StatusNotFound, "任务不存在")
			return
		}
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, res)
}

func (h *Handler) ListSchedules(w http.ResponseWriter, r *http.Request) {
	items, err := h.ST.ListSchedules()
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, map[string]any{"items": items, "total": len(items)})
}

func (h *Handler) CreateSchedule(w http.ResponseWriter, r *http.Request) {
	var body struct {
		TaskID       int64   `json:"task_id"`
		TaskName     string  `json:"task_name"`
		RunAt        *string `json:"run_at"`        // UTC ISO8601；空=立即到期语义由调用方决定
		IntervalDays *int    `json:"interval_days"` // 0=一次性
		Remark       *string `json:"remark"`
	}
	if err := h.decode(r, &body); err != nil || body.TaskID <= 0 || strings.TrimSpace(body.TaskName) == "" {
		api.Fail(w, http.StatusBadRequest, "参数错误：需要 task_id 与 task_name")
		return
	}
	interval := 0
	if body.IntervalDays != nil {
		interval = *body.IntervalDays
	}
	if interval < 0 {
		api.Fail(w, http.StatusBadRequest, "interval_days ≥ 0")
		return
	}
	in := store.ScheduleInput{TaskID: body.TaskID, TaskName: strings.TrimSpace(body.TaskName), RunAt: body.RunAt, IntervalDays: interval, Remark: body.Remark}
	sc, err := h.ST.CreateSchedule(in)
	if err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, sc)
}

func (h *Handler) PatchSchedule(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var body struct {
		TaskName     *string `json:"task_name"`
		IntervalDays *int    `json:"interval_days"`
		Remark       *string `json:"remark"`
	}
	if err := h.decode(r, &body); err != nil {
		api.Fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	if err := h.ST.UpdateSchedule(id, body.TaskName, body.IntervalDays, body.Remark); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	sc, _ := h.ST.GetSchedule(id)
	api.OK(w, sc)
}

func (h *Handler) DeleteSchedule(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err := h.ST.DeleteSchedule(id); err != nil {
		st, msg := api.ErrStatus(err)
		api.Fail(w, st, msg)
		return
	}
	api.OK(w, nil)
}
