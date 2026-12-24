package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

func parseISO(s string) (time.Time, error) {
	for _, layout := range []string{"2006-01-02T15:04:05Z", time.RFC3339, "2006-01-02 15:04:05"} {
		t, err := time.Parse(layout, s)
		if err == nil {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("非法时间: %s", s)
}

// ---------- 扫描策略 ----------

func (s *Store) GetPolicy() (ScanPolicy, error) {
	var p ScanPolicy
	err := s.db.QueryRow(`SELECT id, window_days, page_size, max_pages, enabled, updated_at FROM scan_policy ORDER BY id LIMIT 1`).
		Scan(&p.ID, &p.WindowDays, &p.PageSize, &p.MaxPages, &p.Enabled, &p.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func (s *Store) UpdatePolicy(id int64, windowDays *int64, pageSize, maxPages, enabled *int) error {
	p, err := s.GetPolicy()
	if err != nil {
		return err
	}
	if id == 0 {
		id = p.ID
	}
	if windowDays != nil {
		if _, err := s.db.Exec(`UPDATE scan_policy SET window_days = ? WHERE id = ?`, *windowDays, id); err != nil {
			return err
		}
	}
	if pageSize != nil {
		if _, err := s.db.Exec(`UPDATE scan_policy SET page_size = ? WHERE id = ?`, *pageSize, id); err != nil {
			return err
		}
	}
	if maxPages != nil {
		if _, err := s.db.Exec(`UPDATE scan_policy SET max_pages = ? WHERE id = ?`, *maxPages, id); err != nil {
			return err
		}
	}
	if enabled != nil {
		if _, err := s.db.Exec(`UPDATE scan_policy SET enabled = ? WHERE id = ?`, *enabled, id); err != nil {
			return err
		}
	}
	_, err = s.db.Exec(`UPDATE scan_policy SET updated_at = ? WHERE id = ?`, Now(), id)
	return err
}

// ---------- 任务 ----------

func (s *Store) ListTasks() ([]Task, error) {
	rows, err := s.db.Query(`SELECT t.id, t.group_id, t.policy_id, t.created_at, g.name FROM tasks t
		JOIN domain_groups g ON g.id = t.group_id ORDER BY t.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.GroupID, &t.PolicyID, &t.CreatedAt, &t.GroupName); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) CreateTask(groupID int64, policyID *int64) (Task, error) {
	var g int64
	if err := s.db.QueryRow(`SELECT id FROM domain_groups WHERE id = ?`, groupID).Scan(&g); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, fmt.Errorf("组不存在")
		}
		return Task{}, err
	}
	now := Now()
	res, err := s.db.Exec(`INSERT INTO tasks (group_id, policy_id, created_at) VALUES (?,?,?)`, groupID, policyID, now)
	if err != nil {
		return Task{}, err
	}
	id, _ := res.LastInsertId()
	return Task{ID: id, GroupID: groupID, PolicyID: policyID, CreatedAt: now}, nil
}

// DeleteTask 删除任务。query_history.task_id/schedule_id 为可空溯源外键（无级联），
// 删除前先解除历史记录对任务及其下属调度的引用（置 NULL，历史记录保留），再删任务。
// 删任务同时级联删除其 schedules（schema 定义 ON DELETE CASCADE）。
func (s *Store) DeleteTask(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE query_history SET task_id = NULL, schedule_id = NULL WHERE task_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// TaskPolicy 返回任务生效策略：task.policy_id 非空用之，否则全局默认。
func (s *Store) TaskPolicy(task Task) (ScanPolicy, error) {
	if task.PolicyID != nil {
		var p ScanPolicy
		err := s.db.QueryRow(`SELECT id, window_days, page_size, max_pages, enabled, updated_at FROM scan_policy WHERE id = ?`, *task.PolicyID).
			Scan(&p.ID, &p.WindowDays, &p.PageSize, &p.MaxPages, &p.Enabled, &p.UpdatedAt)
		if err == nil {
			return p, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return p, err
		}
	}
	return s.GetPolicy()
}

// ---------- 调度 ----------

func (s *Store) ListSchedules() ([]Schedule, error) {
	rows, err := s.db.Query(`SELECT sc.id, sc.task_id, sc.task_name, sc.run_at, sc.interval_days, sc.status, sc.remark, sc.created_at, sc.updated_at,
		t.group_id, g.name
		FROM schedules sc
		JOIN tasks t ON t.id = sc.task_id
		JOIN domain_groups g ON g.id = t.group_id
		ORDER BY sc.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var sc Schedule
		if err := rows.Scan(&sc.ID, &sc.TaskID, &sc.TaskName, &sc.RunAt, &sc.IntervalDays, &sc.Status, &sc.Remark, &sc.CreatedAt, &sc.UpdatedAt,
			&sc.GroupID, &sc.GroupName); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

type ScheduleInput struct {
	TaskID       int64
	TaskName     string
	RunAt        *string
	IntervalDays int
	Remark       *string
}

func (s *Store) CreateSchedule(in ScheduleInput) (Schedule, error) {
	now := Now()
	res, err := s.db.Exec(`INSERT INTO schedules (task_id, task_name, run_at, interval_days, status, remark, created_at, updated_at)
		VALUES (?,?,?,?,0,?,?,?)`, in.TaskID, in.TaskName, in.RunAt, in.IntervalDays, in.Remark, now, now)
	if err != nil {
		return Schedule{}, err
	}
	id, _ := res.LastInsertId()
	return Schedule{ID: id, TaskID: in.TaskID, TaskName: in.TaskName, RunAt: in.RunAt, IntervalDays: in.IntervalDays, Status: 0, Remark: in.Remark, CreatedAt: now, UpdatedAt: now}, nil
}

// UpdateSchedule 配置修改时 run_at 重新按"当前时间 + interval_days 天"起算，status 回 0（§4.4）。
func (s *Store) UpdateSchedule(id int64, taskName *string, intervalDays *int, remark *string) error {
	cur, err := s.GetSchedule(id)
	if err != nil {
		return err
	}
	name := cur.TaskName
	if taskName != nil {
		name = *taskName
	}
	interval := cur.IntervalDays
	if intervalDays != nil {
		interval = *intervalDays
	}
	rm := cur.Remark
	if remark != nil {
		rm = remark
	}
	var newRunAt any
	if interval > 0 {
		newRunAt = AddDays(Now(), interval)
	} else {
		newRunAt = nil // 一次性任务无自动顺延，等手动设置 run_at
	}
	_, err = s.db.Exec(`UPDATE schedules SET task_name = ?, interval_days = ?, remark = ?, run_at = ?, status = 0, updated_at = ? WHERE id = ?`,
		name, interval, rm, newRunAt, Now(), id)
	return err
}

func (s *Store) GetSchedule(id int64) (Schedule, error) {
	var sc Schedule
	err := s.db.QueryRow(`SELECT sc.id, sc.task_id, sc.task_name, sc.run_at, sc.interval_days, sc.status, sc.remark, sc.created_at, sc.updated_at,
		t.group_id, g.name
		FROM schedules sc
		JOIN tasks t ON t.id = sc.task_id
		JOIN domain_groups g ON g.id = t.group_id
		WHERE sc.id = ?`, id).
		Scan(&sc.ID, &sc.TaskID, &sc.TaskName, &sc.RunAt, &sc.IntervalDays, &sc.Status, &sc.Remark, &sc.CreatedAt, &sc.UpdatedAt,
			&sc.GroupID, &sc.GroupName)
	if errors.Is(err, sql.ErrNoRows) {
		return sc, ErrNotFound
	}
	return sc, err
}

// DeleteSchedule 删除调度；先解除历史记录的 schedule_id 引用（置 NULL，保留历史）。
func (s *Store) DeleteSchedule(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE query_history SET schedule_id = NULL WHERE schedule_id = ?`, id); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// DueSchedules 到期待执行调度（调度器轮询：status=0 AND run_at <= now）。
func (s *Store) DueSchedules(nowUTC string) ([]Schedule, error) {
	rows, err := s.db.Query(`SELECT sc.id, sc.task_id, sc.task_name, sc.run_at, sc.interval_days, sc.status, sc.remark, sc.created_at, sc.updated_at,
		t.group_id, g.name
		FROM schedules sc
		JOIN tasks t ON t.id = sc.task_id
		JOIN domain_groups g ON g.id = t.group_id
		WHERE sc.status = 0 AND sc.run_at IS NOT NULL AND sc.run_at <= ? ORDER BY sc.run_at`, nowUTC)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Schedule{}
	for rows.Next() {
		var sc Schedule
		if err := rows.Scan(&sc.ID, &sc.TaskID, &sc.TaskName, &sc.RunAt, &sc.IntervalDays, &sc.Status, &sc.Remark, &sc.CreatedAt, &sc.UpdatedAt,
			&sc.GroupID, &sc.GroupName); err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

// ScheduleRunning / ScheduleDone / ScheduleReschedule 供调度器生命周期使用。
func (s *Store) ScheduleRunning(id int64) error {
	_, err := s.db.Exec(`UPDATE schedules SET status = 1, updated_at = ? WHERE id = ?`, Now(), id)
	return err
}

// ScheduleDone 按 §4.4 顺延规则收尾：interval>0 顺延 run_at 回 0；一次性 run_at 置 NULL、status=2。
func (s *Store) ScheduleDone(id int64, failed bool) error {
	sc, err := s.GetSchedule(id)
	if err != nil {
		return err
	}
	status := 2
	if failed {
		status = 3
	}
	if sc.IntervalDays > 0 {
		next := AddDays(*sc.RunAt, sc.IntervalDays) // 顺延基于上次计划时间
		_, err = s.db.Exec(`UPDATE schedules SET run_at = ?, status = 0, updated_at = ? WHERE id = ?`, next, Now(), id)
		return err
	}
	_, err = s.db.Exec(`UPDATE schedules SET run_at = NULL, status = ?, updated_at = ? WHERE id = ?`, status, Now(), id)
	return err
}

// AddDays 在 ISO8601 UTC 时间上增加 n 天。
func AddDays(iso string, n int) string {
	t, err := parseISO(iso)
	if err != nil {
		return iso
	}
	return t.UTC().AddDate(0, 0, n).Format("2006-01-02T15:04:05Z")
}

// ---------- 查询历史 ----------

// CreateHistory 写起始行（status 先置 1 执行中）。
func (s *Store) CreateHistory(h *QueryHistory) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO query_history
		(domain_id, task_id, schedule_id, platform, key_id, window_start, window_end,
		 fetched_count, new_count, status, started_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		h.DomainID, h.TaskID, h.ScheduleID, h.Platform, h.KeyID, h.WindowStart, h.WindowEnd,
		h.FetchedCount, h.NewCount, h.Status, h.StartedAt, Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateHistoryPrecheck 预检后回写 reported_total 与预估 cost。
func (s *Store) UpdateHistoryPrecheck(id, reportedTotal, cost int64) error {
	_, err := s.db.Exec(`UPDATE query_history SET reported_total = ?, cost = ? WHERE id = ?`, reportedTotal, cost, id)
	return err
}

func (s *Store) SetHistoryRemark(id int64, remark string) error {
	_, err := s.db.Exec(`UPDATE query_history SET remark = ? WHERE id = ?`, remark, id)
	return err
}

// GetHistoryRaw 取单条历史（含 raw 指针），供下载接口。
func (s *Store) GetHistoryRaw(id int64) (QueryHistory, error) {
	var h QueryHistory
	err := s.db.QueryRow(`SELECT h.id, h.domain_id, h.task_id, h.schedule_id, h.platform, h.key_id, h.window_start, h.window_end,
		h.reported_total, h.fetched_count, h.new_count, h.cost, h.status, h.error, h.started_at, h.finished_at, h.remark,
		h.raw_path, h.raw_size, h.raw_sha256, h.created_at, d.domain, COALESCE(k.name, ''), g.name
		FROM query_history h
		JOIN domains d ON d.id = h.domain_id
		JOIN domain_groups g ON g.id = d.group_id
		LEFT JOIN api_keys k ON k.id = h.key_id WHERE h.id = ?`, id).
		Scan(&h.ID, &h.DomainID, &h.TaskID, &h.ScheduleID, &h.Platform, &h.KeyID, &h.WindowStart, &h.WindowEnd,
			&h.ReportedTotal, &h.FetchedCount, &h.NewCount, &h.Cost, &h.Status, &h.Error, &h.StartedAt, &h.FinishedAt, &h.Remark,
			&h.RawPath, &h.RawSize, &h.RawSha256, &h.CreatedAt, &h.DomainName, &h.KeyName, &h.GroupName)
	if errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	}
	return h, err
}

// UpdateHistoryRaw 回写原始响应归档指针。
func (s *Store) UpdateHistoryRaw(id int64, rawPath string, rawSize int64, rawSha256 string) error {
	_, err := s.db.Exec(`UPDATE query_history SET raw_path = ?, raw_size = ?, raw_sha256 = ? WHERE id = ?`,
		rawPath, rawSize, rawSha256, id)
	return err
}

// UpdateHistoryCost 轮末修正 cost 为实取条数（真实计费量）。
func (s *Store) UpdateHistoryCost(id int64, cost int64) error {
	_, err := s.db.Exec(`UPDATE query_history SET cost = ? WHERE id = ?`, cost, id)
	return err
}

// ClearHistoryRaw 清空原始归档指针（文件已被保留策略删除）。
func (s *Store) ClearHistoryRaw(id int64) error {
	_, err := s.db.Exec(`UPDATE query_history SET raw_path = NULL, raw_size = NULL, raw_sha256 = NULL WHERE id = ?`, id)
	return err
}

// FinalizeHistory 结束回写 finished_at/status/error。
func (s *Store) FinalizeHistory(id int64, fetched, newCount, status int, errMsg *string, remark string) error {
	q := `UPDATE query_history SET finished_at = ?, fetched_count = ?, new_count = ?, status = ?, error = ?`
	args := []any{Now(), fetched, newCount, status, errMsg}
	if remark != "" {
		q += `, remark = ?`
		args = append(args, remark)
	}
	q += ` WHERE id = ?`
	args = append(args, id)
	_, err := s.db.Exec(q, args...)
	return err
}

// HistoryFilter 查询历史筛选条件（全部可选，零值 = 不过滤）。
type HistoryFilter struct {
	GroupID  int64  // 域名组（经 domains 关联）
	DomainID int64  // 域名 id
	Platform string // 平台（前缀匹配 quake/fofa）
	KeyID    *int64 // 使用的 Key
	Status   *int   // 状态 0/1/2
	ErrorKw  string // 错误/备注关键词子串
	Keyword  string // 综合关键词：域名/错误/备注 任一命中
	From, To string // started_at 时间范围（UTC ISO，含头尾）
}

func (s *Store) ListHistory(f HistoryFilter, p Page) ([]QueryHistory, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	if f.GroupID > 0 {
		where += " AND d.group_id = ?"
		args = append(args, f.GroupID)
	}
	if f.DomainID > 0 {
		where += " AND h.domain_id = ?"
		args = append(args, f.DomainID)
	}
	if f.Platform != "" {
		where += " AND h.platform LIKE ?"
		args = append(args, f.Platform+"%")
	}
	if f.KeyID != nil {
		where += " AND h.key_id = ?"
		args = append(args, *f.KeyID)
	}
	if f.Status != nil {
		where += " AND h.status = ?"
		args = append(args, *f.Status)
	}
	if f.ErrorKw != "" {
		where += " AND (h.error LIKE ? OR h.remark LIKE ?)"
		args = append(args, "%"+f.ErrorKw+"%", "%"+f.ErrorKw+"%")
	}
	if f.From != "" {
		where += " AND h.started_at >= ?"
		args = append(args, f.From)
	}
	if f.To != "" {
		where += " AND h.started_at <= ?"
		args = append(args, f.To)
	}
	if f.Keyword != "" {
		kw := "%" + strings.ToLower(f.Keyword) + "%"
		where += " AND (d.domain LIKE ? OR h.error LIKE ? OR h.remark LIKE ?)"
		args = append(args, kw, kw, kw)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM query_history h JOIN domains d ON d.id = h.domain_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT h.id, h.domain_id, h.task_id, h.schedule_id, h.platform, h.key_id, h.window_start, h.window_end,
		h.reported_total, h.fetched_count, h.new_count, h.cost, h.status, h.error, h.started_at, h.finished_at, h.remark,
		h.raw_path, h.raw_size, h.raw_sha256, h.created_at,
		d.domain, COALESCE(k.name, ''), g.name
		FROM query_history h
		JOIN domains d ON d.id = h.domain_id
		JOIN domain_groups g ON g.id = d.group_id
		LEFT JOIN api_keys k ON k.id = h.key_id ` + where + ` ORDER BY h.id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []QueryHistory{}
	for rows.Next() {
		var h QueryHistory
		if err := rows.Scan(&h.ID, &h.DomainID, &h.TaskID, &h.ScheduleID, &h.Platform, &h.KeyID, &h.WindowStart, &h.WindowEnd,
			&h.ReportedTotal, &h.FetchedCount, &h.NewCount, &h.Cost, &h.Status, &h.Error, &h.StartedAt, &h.FinishedAt, &h.Remark,
			&h.RawPath, &h.RawSize, &h.RawSha256, &h.CreatedAt,
			&h.DomainName, &h.KeyName, &h.GroupName); err != nil {
			return nil, 0, err
		}
		out = append(out, h)
	}
	return out, total, rows.Err()
}

// ---------- 查询结果 ----------

// ResultFilter 查询结果筛选条件（全部可选，零值 = 不过滤）。
type ResultFilter struct {
	GroupID    int64  // 域名组（经 domains 关联）
	DomainID   int64  // 域名 id
	HistoryID  int64  // 轮次 id
	IP         string // ip 子串匹配
	Port       *int64 // 端口精确
	Service    string // 协议（前缀匹配，如 http）
	StatusCode *int64 // 状态码精确
	Title      string // 标题子串
	Licence    string // 备案号子串
	Country    string // 国家（前缀）
	Province   string // 省份（前缀）
	Keyword    string // 综合关键词：url/host/title/ip/域名 任一命中
	From, To   string // created_at 时间范围（UTC ISO，含头尾）
}

func (s *Store) ListResults(f ResultFilter, p Page) ([]QueryResult, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	if f.GroupID > 0 {
		where += " AND d.group_id = ?"
		args = append(args, f.GroupID)
	}
	if f.DomainID > 0 {
		where += " AND r.domain_id = ?"
		args = append(args, f.DomainID)
	}
	if f.HistoryID > 0 {
		where += " AND r.history_id = ?"
		args = append(args, f.HistoryID)
	}
	if f.IP != "" {
		where += " AND r.ip LIKE ?"
		args = append(args, "%"+f.IP+"%")
	}
	if f.Port != nil {
		where += " AND r.port = ?"
		args = append(args, *f.Port)
	}
	if f.Service != "" {
		where += " AND r.service_name LIKE ?"
		args = append(args, f.Service+"%")
	}
	if f.StatusCode != nil {
		where += " AND r.status_code = ?"
		args = append(args, *f.StatusCode)
	}
	if f.Title != "" {
		where += " AND r.title LIKE ?"
		args = append(args, "%"+f.Title+"%")
	}
	if f.Licence != "" {
		where += " AND r.licence LIKE ?"
		args = append(args, "%"+f.Licence+"%")
	}
	if f.Country != "" {
		where += " AND r.country_cn LIKE ?"
		args = append(args, f.Country+"%")
	}
	if f.Province != "" {
		where += " AND r.province_cn LIKE ?"
		args = append(args, f.Province+"%")
	}
	if f.From != "" {
		where += " AND r.created_at >= ?"
		args = append(args, f.From)
	}
	if f.To != "" {
		where += " AND r.created_at <= ?"
		args = append(args, f.To)
	}
	if f.Keyword != "" {
		kw := "%" + strings.ToLower(f.Keyword) + "%"
		where += " AND (r.url LIKE ? OR r.host LIKE ? OR r.title LIKE ? OR r.ip LIKE ? OR d.domain LIKE ? OR r.licence LIKE ?)"
		args = append(args, kw, kw, kw, kw, kw, kw)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM query_results r JOIN domains d ON d.id = r.domain_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT r.id, r.domain_id, r.history_id, r.url, r.host, r.ip, r.port, r.service_name, r.status_code,
		r.title, r.licence, r.unit, r.country_cn, r.province_cn, r.created_at, d.domain, g.name
		FROM query_results r
		JOIN domains d ON d.id = r.domain_id
		JOIN domain_groups g ON g.id = d.group_id ` + where + ` ORDER BY r.id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []QueryResult{}
	for rows.Next() {
		var r QueryResult
		if err := rows.Scan(&r.ID, &r.DomainID, &r.HistoryID, &r.URL, &r.Host, &r.IP, &r.Port, &r.ServiceName, &r.StatusCode,
			&r.Title, &r.Licence, &r.Unit, &r.CountryCN, &r.ProvinceCN, &r.CreatedAt, &r.DomainName, &r.GroupName); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// InsertResult 单条明细插入（方案 B 不去重），返回行 id。
func (s *Store) InsertResult(domainID int64, historyID int64, r QueryResult) (int64, error) {
	res, err := s.db.Exec(`INSERT INTO query_results
		(domain_id, history_id, url, host, ip, port, service_name, status_code, title, licence, unit, country_cn, province_cn, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		domainID, nullIfZero(historyID), r.URL, r.Host, r.IP, r.Port, r.ServiceName, r.StatusCode, r.Title, r.Licence, r.Unit, r.CountryCN, r.ProvinceCN, Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func nullIfZero(id int64) any {
	if id == 0 {
		return nil
	}
	return id
}

// ---------- 资产视图（URL 归一化去重） ----------

// AssetFilter 资产视图筛选。
type AssetFilter struct {
	GroupID int64  // 组
	Domain  string // 域名（精确）
	Keyword string // 域名模糊片段
}

// AssetRow 资产视图一行（URL 归一化去重后）。
type AssetRow struct {
	GroupName   string  `json:"group_name"`
	Domain      string  `json:"domain"`
	URL         *string `json:"url"`
	Host        *string `json:"host"`
	Title       *string `json:"title"`
	StatusCode  *int64  `json:"status_code"`
	Licence     *string `json:"licence"`
	Unit        *string `json:"unit"`
	IP          *string `json:"ip"`
	Port        *int64  `json:"port"`
	ServiceName *string `json:"service_name"`
	LastSeen    string  `json:"last_seen"`
}

// ListAssets 按"域名 + trim(url,'/') 去尾斜杠"归一化去重，每资产取最新一轮明细。
func (s *Store) ListAssets(f AssetFilter, p Page) ([]AssetRow, int, error) {
	where := "WHERE r.url IS NOT NULL AND r.url <> ''"
	args := []any{}
	if f.GroupID > 0 {
		where += " AND g.id = ?"
		args = append(args, f.GroupID)
	}
	if f.Domain != "" {
		where += " AND d.domain = ?"
		args = append(args, f.Domain)
	}
	if f.Keyword != "" {
		// 关键词匹配 url/host/域名 三列——子域资产（如 12ae....api.obs.zjcloud.com）的
		// 关键词可能只出现在 url/host 中，而不在所属域名（zjcloud.com）里
		kw := "%" + f.Keyword + "%"
		where += " AND (r.url LIKE ? OR r.host LIKE ? OR d.domain LIKE ?)"
		args = append(args, kw, kw, kw)
	}
	base := `SELECT r.domain_id, g.name AS group_name, d.domain, r.url, r.host, r.title, r.status_code,
		r.licence, r.unit, r.ip, r.port, r.service_name, r.created_at AS last_seen, r.history_id, r.id AS result_id,
		trim(r.url, '/') AS url_key
		FROM query_results r
		JOIN domains d ON d.id = r.domain_id
		JOIN domain_groups g ON g.id = d.group_id ` + where

	// total：与列表同口径的 ROW_NUMBER 去重计数
	// （注意：SQLite 标准 COUNT(DISTINCT a, b) 多参数不可用/语义不稳，不能用 DISTINCT 双列计数）
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM (
		SELECT ROW_NUMBER() OVER (
			PARTITION BY r.domain_id, trim(r.url, '/')
			ORDER BY r.history_id DESC, r.id DESC
		) AS rn
		FROM query_results r
		JOIN domains d ON d.id = r.domain_id
		JOIN domain_groups g ON g.id = d.group_id `+where+`) WHERE rn = 1`, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := `SELECT group_name, domain, url, host, title, status_code, licence, unit, ip, port, service_name, last_seen
		FROM (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY domain_id, url_key
				ORDER BY history_id DESC, result_id DESC
			) AS rn FROM (` + base + `)
		) WHERE rn = 1
		ORDER BY domain, url_key LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []AssetRow{}
	for rows.Next() {
		var a AssetRow
		if err := rows.Scan(&a.GroupName, &a.Domain, &a.URL, &a.Host, &a.Title, &a.StatusCode, &a.Licence,
			&a.Unit, &a.IP, &a.Port, &a.ServiceName, &a.LastSeen); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// LinkFilter 资源线索筛选。
type LinkFilter struct {
	GroupID  int64  // 组
	Category string // 类别（img/other/iframe/script/http_path/url_load）
	Inner    *int   // 站内外三态 0/1
	Keyword  string // 资源 URL / 来源资产 子串
}

// LinkRow 资源线索一行。
type LinkRow struct {
	ID        int64   `json:"id"`
	GroupName string  `json:"group_name"`
	Domain    string  `json:"domain"`
	SourceURL *string `json:"source_url"`
	Category  string  `json:"category"`
	URL       string  `json:"url"`
	IsInner   *int    `json:"is_inner"`
	FirstSeen string  `json:"first_seen"`
	LastSeen  string  `json:"last_seen"`
}

// ListLinks 资源线索查询（默认站外与 iframe/script 优先——渗透高价值线索置前）。
func (s *Store) ListLinks(f LinkFilter, p Page) ([]LinkRow, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	if f.GroupID > 0 {
		where += " AND g.id = ?"
		args = append(args, f.GroupID)
	}
	if f.Category != "" {
		where += " AND l.category = ?"
		args = append(args, f.Category)
	}
	if f.Inner != nil {
		if *f.Inner == -1 {
			where += " AND l.is_inner IS NULL"
		} else {
			where += " AND l.is_inner = ?"
			args = append(args, *f.Inner)
		}
	}
	if f.Keyword != "" {
		kw := "%" + f.Keyword + "%"
		where += " AND (l.url LIKE ? OR l.source_url LIKE ? OR d.domain LIKE ?)"
		args = append(args, kw, kw, kw)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM link_resources l
		JOIN domains d ON d.id = l.domain_id
		JOIN domain_groups g ON g.id = d.group_id `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT l.id, g.name, d.domain, l.source_url, l.category, l.url, l.is_inner, l.first_seen, l.last_seen
		FROM link_resources l
		JOIN domains d ON d.id = l.domain_id
		JOIN domain_groups g ON g.id = d.group_id ` + where + `
		ORDER BY CASE WHEN l.is_inner IS NULL THEN 0 WHEN l.is_inner = 0 THEN 1 ELSE 2 END,
		         CASE WHEN l.category IN ('iframe','script') THEN 0 ELSE 1 END,
		         l.last_seen DESC, l.id DESC
		LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []LinkRow{}
	for rows.Next() {
		var a LinkRow
		if err := rows.Scan(&a.ID, &a.GroupName, &a.Domain, &a.SourceURL, &a.Category, &a.URL,
			&a.IsInner, &a.FirstSeen, &a.LastSeen); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// BatchDeleteLinks 批量删除资源线索（事务）。
func (s *Store) BatchDeleteLinks(ids []int64) (int, []map[string]any, error) {
	ok, failed := 0, []map[string]any{}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		res, e := tx.Exec(`DELETE FROM link_resources WHERE id = ?`, id)
		if e != nil {
			failed = append(failed, map[string]any{"id": id, "reason": e.Error()})
			continue
		}
		if ra, _ := res.RowsAffected(); ra == 0 {
			failed = append(failed, map[string]any{"id": id, "reason": "不存在"})
			continue
		}
		ok++
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return ok, failed, nil
}

// ---------- MCP 配置 ----------

// MCPConfig MCP 鉴权配置（单行）。
type MCPConfig struct {
	ID        int64  `json:"id"`
	Token     string `json:"token"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// GetOrCreateMCPConfig 取 MCP 配置；不存在则生成 UUID token。
func (s *Store) GetOrCreateMCPConfig() (MCPConfig, error) {
	var m MCPConfig
	err := s.db.QueryRow(`SELECT id, token, created_at, updated_at FROM mcp_config ORDER BY id LIMIT 1`).
		Scan(&m.ID, &m.Token, &m.CreatedAt, &m.UpdatedAt)
	if err == nil {
		return m, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return m, err
	}
	token := newUUID()
	now := Now()
	res, ierr := s.db.Exec(`INSERT INTO mcp_config (token, created_at, updated_at) VALUES (?,?,?)`, token, now, now)
	if ierr != nil {
		return m, ierr
	}
	id, _ := res.LastInsertId()
	return MCPConfig{ID: id, Token: token, CreatedAt: now, UpdatedAt: now}, nil
}

// ResetMCPToken 重置 MCP token（新 UUID）。
func (s *Store) ResetMCPToken() (MCPConfig, error) {
	if _, err := s.GetOrCreateMCPConfig(); err != nil {
		return MCPConfig{}, err
	}
	token := newUUID()
	now := Now()
	_, err := s.db.Exec(`UPDATE mcp_config SET token = ?, updated_at = ? WHERE id = (SELECT id FROM mcp_config ORDER BY id LIMIT 1)`, token, now)
	if err != nil {
		return MCPConfig{}, err
	}
	return s.GetOrCreateMCPConfig()
}

func newUUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// RecalcLinkInner 存量重算 link_resources.is_inner（本地归属判定）。
// 遍历每行，资源 host 与所属域名做域树匹配；data:/非完整URL 判站内。
func (s *Store) RecalcLinkInner() (updated int64, err error) {
	rows, err := s.db.Query(`SELECT l.id, l.url, d.domain FROM link_resources l
		JOIN domains d ON d.id = l.domain_id`)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var updates []struct {
		id   int64
		ival int
	}
	for rows.Next() {
		var id int64
		var url, domain string
		if err := rows.Scan(&id, &url, &domain); err != nil {
			return 0, err
		}
		lu := strings.ToLower(url)
		var iv int
		switch {
		case strings.HasPrefix(lu, "data:"):
			iv = 1 // data: 内联资源
		case !strings.Contains(lu, "://"):
			iv = 1 // 路径类天然站内
		default:
			u := strings.TrimPrefix(strings.TrimPrefix(lu, "https://"), "http://")
			if i := strings.IndexAny(u, "/?#"); i >= 0 {
				u = u[:i]
			}
			u = strings.TrimSuffix(u, "/")
			h := strings.ToLower(u)
			dl := strings.ToLower(domain)
			if h == dl || strings.HasSuffix(h, "."+dl) {
				iv = 1
			} else {
				iv = 0
			}
		}
		updates = append(updates, struct {
			id   int64
			ival int
		}{id, iv})
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	rows.Close()
	for _, u := range updates {
		if _, err := s.db.Exec(`UPDATE link_resources SET is_inner = ? WHERE id = ?`, u.ival, u.id); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

// UpsertLinkResource 资源线索入库（UNIQUE 冲突刷新 last_seen 取更晚）。
func (s *Store) UpsertLinkResource(domainID, historyID int64, sourceURL, category, url string, isInner *int, seenAt string) error {
	_, err := s.db.Exec(`INSERT INTO link_resources
		(domain_id, history_id, source_url, category, url, is_inner, first_seen, last_seen)
		VALUES (?,?,?,?,?,?,?,?)
		ON CONFLICT(domain_id, source_url, category, url) DO UPDATE SET
		last_seen = excluded.last_seen
		WHERE excluded.last_seen > link_resources.last_seen`,
		domainID, historyID, sourceURL, category, url, isInner, seenAt, seenAt)
	return err
}

// ---------- 其他资产（人工录入） ----------

// ParseOtherAssetURL 纯网址规范化：小写 scheme/host、去尾斜杠与空白，提取 host。
// 输入示例：https://www.yzrc.net/company/c_show-id_2101847448.html
func ParseOtherAssetURL(raw string) (url, host string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", fmt.Errorf("URL 不能为空")
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	scheme, rest, ok := strings.Cut(s, "://")
	if !ok || scheme == "" {
		return "", "", fmt.Errorf("URL 格式无效")
	}
	hostPart := rest
	if i := strings.IndexAny(hostPart, "/?#"); i >= 0 {
		hostPart = hostPart[:i]
	}
	hostPart = strings.ToLower(strings.TrimSuffix(hostPart, "."))
	if hostPart == "" {
		return "", "", fmt.Errorf("URL 缺少主机名")
	}
	// host 简单校验：字母数字点与连字符、可含端口
	for _, c := range hostPart {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '-' || c == ':') {
			return "", "", fmt.Errorf("URL 主机名含非法字符 %q", string(c))
		}
	}
	// url 归一化：scheme://host 小写 + 保留原始路径
	path := ""
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		path = rest[i:]
	}
	if path == "" {
		path = "/"
	}
	return strings.ToLower(scheme) + "://" + hostPart + path, hostPart, nil
}

// ImportOtherAssets 批量导入：去重键 (group_id, url)，冲突刷新 last_seen。
func (s *Store) ImportOtherAssets(groupID int64, urls []string, imported bool) (added, dup int, rejected []map[string]string, err error) {
	rejected = []map[string]string{}
	now := Now()
	for _, raw := range urls {
		u, host, perr := ParseOtherAssetURL(raw)
		if perr != nil {
			rejected = append(rejected, map[string]string{"input": strings.TrimSpace(raw), "reason": perr.Error()})
			continue
		}
		var existID int64
		e := s.db.QueryRow(`SELECT id FROM other_assets WHERE group_id = ? AND url = ?`, groupID, u).Scan(&existID)
		if e == nil {
			if _, ue := s.db.Exec(`UPDATE other_assets SET last_seen = ? WHERE id = ?`, now, existID); ue != nil {
				return added, dup, rejected, ue
			}
			dup++
			continue
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return added, dup, rejected, e
		}
		if _, ie := s.db.Exec(`INSERT INTO other_assets (group_id, url, host, first_seen, last_seen) VALUES (?,?,?,?,?)`,
			groupID, u, host, now, now); ie != nil {
			if isUnique(ie) {
				dup++
				continue
			}
			return added, dup, rejected, ie
		}
		added++
	}
	_ = imported
	return added, dup, rejected, nil
}

// ListOtherAssets 其他资产列表（组/关键词筛选）。
func (s *Store) ListOtherAssets(groupID int64, keyword string, p Page) ([]OtherAsset, int, error) {
	where := "WHERE 1=1"
	args := []any{}
	if groupID > 0 {
		where += " AND oa.group_id = ?"
		args = append(args, groupID)
	}
	if keyword != "" {
		where += " AND (oa.url LIKE ? OR oa.host LIKE ?)"
		args = append(args, "%"+keyword+"%", "%"+keyword+"%")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM other_assets oa `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT oa.id, oa.group_id, g.name, oa.url, oa.host, oa.first_seen, oa.last_seen
		FROM other_assets oa JOIN domain_groups g ON g.id = oa.group_id ` + where + `
		ORDER BY oa.id DESC LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []OtherAsset{}
	for rows.Next() {
		var a OtherAsset
		if err := rows.Scan(&a.ID, &a.GroupID, &a.GroupName, &a.URL, &a.Host, &a.FirstSeen, &a.LastSeen); err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// BatchDeleteOtherAssets 批量删除其他资产（事务）。
func (s *Store) BatchDeleteOtherAssets(ids []int64) (int, []map[string]any, error) {
	ok, failed := 0, []map[string]any{}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		res, e := tx.Exec(`DELETE FROM other_assets WHERE id = ?`, id)
		if e != nil {
			failed = append(failed, map[string]any{"id": id, "reason": e.Error()})
			continue
		}
		if ra, _ := res.RowsAffected(); ra == 0 {
			failed = append(failed, map[string]any{"id": id, "reason": "不存在"})
			continue
		}
		ok++
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return ok, failed, nil
}

func (s *Store) DeleteOtherAsset(id int64) error {
	res, err := s.db.Exec(`DELETE FROM other_assets WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- MCP 查询工具 ----------

// resolveDomain host 精确命中 domains 返回 (精确域名, true)；否则按模糊片段返回 (片段, false)。
func (s *Store) resolveDomain(host string) (string, bool) {
	var exact string
	err := s.db.QueryRow(`SELECT domain FROM domains WHERE domain = ?`, host).Scan(&exact)
	if err == nil {
		return exact, true
	}
	return host, false
}

// mcpHostFromURL 从 URL 提取 host（:8080 端口保留，路径剥离）。
func mcpHostFromURL(raw string) string {
	u := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(strings.TrimSuffix(u, "/"))
}

// MCPAllQuery 明细 URL 去重合并（三视图合并：results/assets/other-assets 的 url）。
func (s *Store) MCPAllQuery(host string) ([]map[string]any, error) {
	dom, exact := s.resolveDomain(host)
	out := []map[string]any{}
	var domainArg any
	if exact {
		domainArg = dom
	} else {
		domainArg = "%" + dom + "%"
	}
	// results 明细 url（去重，取最新）；模糊时数据列直查（url/host/域名 任一命中）
	var resSQL string
	var resArgs []any
	if exact {
		resSQL = `SELECT DISTINCT trim(r.url, '/') FROM query_results r
			JOIN domains d ON d.id = r.domain_id WHERE r.url IS NOT NULL AND r.url <> '' AND d.domain = ?`
		resArgs = []any{domainArg}
	} else {
		resSQL = `SELECT DISTINCT trim(r.url, '/') FROM query_results r
			JOIN domains d ON d.id = r.domain_id WHERE r.url IS NOT NULL AND r.url <> '' AND
			(r.url LIKE ? OR r.host LIKE ? OR d.domain LIKE ?)`
		resArgs = []any{domainArg, domainArg, domainArg}
	}
	rows, err := s.db.Query(resSQL, resArgs...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err == nil && u != "" {
			out = append(out, map[string]any{"source": "query_results", "url": u})
		}
	}
	rows.Close()
	// other-assets：直查 other_assets 表（url/host 双匹配，IP 形式资产可命中）
	oaPat := "%" + host + "%"
	rows, err = s.db.Query(`SELECT DISTINCT url FROM other_assets WHERE url LIKE ? OR LOWER(host) LIKE ? ORDER BY url LIMIT 500`, oaPat, host+"%")
	if err == nil {
		for rows.Next() {
			var u string
			if err := rows.Scan(&u); err == nil && u != "" {
				out = append(out, map[string]any{"source": "other_assets", "url": u})
			}
		}
		rows.Close()
	}
	return out, nil
}

// MCPAssetsQuery 资产视图（URL 归一化去重，每资产最新一轮）。
// 匹配语义：精确域名命中 domains 时按域名树过滤；否则数据列直查（url 子串 / host 前缀），
// 子域输入（如 ai.cmccopen.cn）可直接命中挂在其父域名下的明细。
func (s *Store) MCPAssetsQuery(host string) ([]map[string]any, error) {
	dom, exact := s.resolveDomain(host)
	var domainCond string
	args := []any{}
	if exact {
		domainCond = " AND d.domain = ?"
		args = append(args, dom)
	} else {
		domainCond = " AND (r.url LIKE ? OR r.host LIKE ?)"
		args = append(args, "%"+dom+"%", dom+"%")
	}
	q := `SELECT group_name, domain, url, title, status_code, licence, unit, ip, port, service_name, last_seen
		FROM (
			SELECT *, ROW_NUMBER() OVER (
				PARTITION BY domain_id, url_key
				ORDER BY history_id DESC, result_id DESC
			) AS rn FROM (
				SELECT r.domain_id, g.name AS group_name, d.domain, r.url, r.title, r.status_code,
					r.licence, r.unit, r.ip, r.port, r.service_name, r.created_at AS last_seen,
					r.history_id, r.id AS result_id, trim(r.url, '/') AS url_key
				FROM query_results r
				JOIN domains d ON d.id = r.domain_id
				JOIN domain_groups g ON g.id = d.group_id
				WHERE r.url IS NOT NULL AND r.url <> ''` + domainCond + `
			)
		) WHERE rn = 1 ORDER BY domain, url_key LIMIT 500`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var gn, dom2, u string
		var title, licence, unit, ip, svc, last *string
		var sc, port *int64
		if err := rows.Scan(&gn, &dom2, &u, &title, &sc, &licence, &unit, &ip, &port, &svc, &last); err != nil {
			return nil, err
		}
		out = append(out, map[string]any{
			"group_name": gn, "domain": dom2, "url": u, "title": title, "status_code": sc,
			"licence": licence, "unit": unit, "ip": ip, "port": port, "service_name": svc, "last_seen": last,
		})
	}
	return out, rows.Err()
}

// MCPLinksQuery 资源线索（仅站内 is_inner=1，资源 URL 去重）。
// 匹配语义：精确域名命中按域名树过滤；否则数据列直查（资源 url / 来源资产 子串）。
func (s *Store) MCPLinksQuery(host string) ([]map[string]any, error) {
	dom, exact := s.resolveDomain(host)
	var domainCond string
	args := []any{}
	if exact {
		domainCond = " AND d.domain = ?"
		args = append(args, dom)
	} else {
		domainCond = " AND (l.url LIKE ? OR l.source_url LIKE ?)"
		args = append(args, "%"+dom+"%", "%"+dom+"%")
	}
	q := `SELECT DISTINCT l.url FROM link_resources l
		JOIN domains d ON d.id = l.domain_id
		WHERE l.is_inner = 1` + domainCond + ` ORDER BY l.url LIMIT 500`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err == nil && u != "" {
			out = append(out, map[string]any{"source": "link_resources", "url": u})
		}
	}
	return out, rows.Err()
}

// MCPOtherAssetsQuery 其他资产 URL（去重）。
// 直接查 other_assets 表本身（url 或 host 匹配，host 含端口形态），
// 不绕道 domains——IP 形式资产不在 domains 表中，绕道会导致永远查不到。
// 输入语义：输入含 "://" 视为 url（子串匹配 url）；否则视为 host/ip（匹配 host 精确、host 前缀(带端口) 或 url 子串）。
func (s *Store) MCPOtherAssetsQuery(input string) ([]map[string]any, error) {
	input = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(input), "/"))
	isURL := strings.Contains(input, "://")
	q := `SELECT DISTINCT url FROM other_assets WHERE url LIKE ? OR LOWER(host) LIKE ? ORDER BY url LIMIT 500`
	urlPat := "%" + input + "%"
	hostPat := input + "%"
	if isURL {
		// url 输入：全串子串匹配 url 列；host 列匹配其 host 部分
		urlPat = "%" + mcpHostFromURL(input) + "%"
		hostPat = mcpHostFromURL(input) + "%"
	}
	rows, err := s.db.Query(q, urlPat, hostPat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []map[string]any{}
	seen := map[string]bool{}
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err == nil && u != "" && !seen[u] {
			seen[u] = true
			out = append(out, map[string]any{"source": "other_assets", "url": u})
		}
	}
	return out, rows.Err()
}

// ---------- 概览 ----------

type Overview struct {
	DomainTotal      int               `json:"domain_total"`
	DomainQueried    int               `json:"domain_queried"`
	DomainPending    int               `json:"domain_pending"`
	GroupCount       int               `json:"group_count"`
	EnabledKeys      int               `json:"enabled_keys"`
	PendingSchedules int               `json:"pending_schedules"`
	Groups           []DomainGroup     `json:"groups"`
	RecentHistory    []QueryHistory    `json:"recent_history"`
	OversizedDomains []OversizedDomain `json:"oversized_domains"`
}

type OversizedDomain struct {
	DomainID    int64  `json:"domain_id"`
	Domain      string `json:"domain"`
	LastCost    int64  `json:"last_cost"`
	MaxCredit   *int64 `json:"max_credit"`
	LastTime    string `json:"last_time"`
	Consecutive int    `json:"consecutive"`
}

func (s *Store) Overview() (Overview, error) {
	var o Overview
	err := s.db.QueryRow(`SELECT
		(SELECT COUNT(*) FROM domains),
		(SELECT COALESCE(SUM(is_queried),0) FROM domains),
		(SELECT COUNT(*) FROM domains WHERE is_queried = 0 AND domain NOT IN (SELECT lower(trim(value)) FROM blacklist)),
		(SELECT COUNT(*) FROM domain_groups),
		(SELECT COUNT(*) FROM api_keys WHERE enabled = 1),
		(SELECT COUNT(*) FROM schedules WHERE status = 0)`).
		Scan(&o.DomainTotal, &o.DomainQueried, &o.DomainPending, &o.GroupCount, &o.EnabledKeys, &o.PendingSchedules)
	if err != nil {
		return o, err
	}
	if o.Groups, err = s.ListGroups(); err != nil {
		return o, err
	}
	if o.RecentHistory, _, err = s.ListHistory(HistoryFilter{}, Page{Limit: 10, Offset: 0}); err != nil {
		return o, err
	}
	// 超大域名：remark 含超大域名提醒的最近轮次，按域名去重，连续两轮未触发即移除（简化：取最近一条 remark 判断）
	rows, err := s.db.Query(`SELECT h.domain_id, d.domain, h.cost, k.max_credit, h.started_at
		FROM query_history h
		JOIN domains d ON d.id = h.domain_id
		LEFT JOIN api_keys k ON k.id = h.key_id
		WHERE h.remark LIKE '%域名过大%'
		ORDER BY h.id DESC LIMIT 100`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	seen := map[int64]bool{}
	o.OversizedDomains = []OversizedDomain{}
	for rows.Next() {
		var od OversizedDomain
		if err := rows.Scan(&od.DomainID, &od.Domain, &od.LastCost, &od.MaxCredit, &od.LastTime); err != nil {
			return o, err
		}
		if seen[od.DomainID] {
			continue
		}
		seen[od.DomainID] = true
		o.OversizedDomains = append(o.OversizedDomains, od)
	}
	return o, rows.Err()
}

// ---------- 任务运行记录（防重复触发） ----------

// runningByTask 内存态由 engine 维护；此处提供任务是否存在校验。
func (s *Store) GetTask(id int64) (Task, error) {
	var t Task
	err := s.db.QueryRow(`SELECT t.id, t.group_id, t.policy_id, t.created_at, g.name FROM tasks t
		JOIN domain_groups g ON g.id = t.group_id WHERE t.id = ?`, id).
		Scan(&t.ID, &t.GroupID, &t.PolicyID, &t.CreatedAt, &t.GroupName)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func nullStr(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}
