package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// ---------- 域名组 ----------

func (s *Store) ListGroups() ([]DomainGroup, error) {
	rows, err := s.db.Query(`SELECT g.id, g.name, g.description, g.created_at,
		COUNT(d.id), COALESCE(SUM(d.is_queried),0),
		COALESCE(SUM(CASE WHEN lower(trim(d.domain)) IN (SELECT lower(trim(value)) FROM blacklist) THEN 1 ELSE 0 END),0)
		FROM domain_groups g LEFT JOIN domains d ON d.group_id = g.id
		GROUP BY g.id ORDER BY g.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DomainGroup
	for rows.Next() {
		var g DomainGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt, &g.DomainCount, &g.QueriedCount, &g.BlockedCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	if out == nil {
		out = []DomainGroup{}
	}
	return out, rows.Err()
}

// CreateGroup 同名（NOCASE）返回已有记录。
func (s *Store) CreateGroup(name, description string) (DomainGroup, bool /*existing*/, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return DomainGroup{}, false, fmt.Errorf("组名不能为空")
	}
	var g DomainGroup
	err := s.db.QueryRow(`SELECT id, name, description, created_at FROM domain_groups WHERE name = ?`, name).
		Scan(&g.ID, &g.Name, &g.Description, &g.CreatedAt)
	if err == nil {
		return g, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return DomainGroup{}, false, err
	}
	now := Now()
	res, err := s.db.Exec(`INSERT INTO domain_groups (name, description, created_at) VALUES (?,?,?)`, name, description, now)
	if err != nil {
		return DomainGroup{}, false, err
	}
	id, _ := res.LastInsertId()
	return DomainGroup{ID: id, Name: name, Description: description, CreatedAt: now}, false, nil
}

func (s *Store) DeleteGroup(id int64) error {
	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM domains WHERE group_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrConflict // 组内仍有域名
	}
	res, err := s.db.Exec(`DELETE FROM domain_groups WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	// 组内域名已清空，tasks 由外键 CASCADE 走数据库约束；此处组无域名时任务仍可能引用组 ——
	// tasks.group_id 为 CASCADE，删除组会级联删任务。
	return nil
}

// ---------- 域名 ----------

// ValidateDomainName 仅接受域名格式，拒绝 IPv4/IPv6。返回规范化后的域名或错误。
func ValidateDomainName(raw string) (string, error) {
	return normalizeDomain(raw)
}

type DomainFilter struct {
	GroupID  int64
	Queried  *int
	Priority *int
	Q        string
}

const domainCols = `d.id, d.domain, d.group_id, d.source, d.created_at, d.is_queried, d.priority, d.last_query_time, d.last_query_platform, d.asset_type`

func scanDomain(row interface{ Scan(...any) error }) (Domain, error) {
	var d Domain
	err := row.Scan(&d.ID, &d.Domain, &d.GroupID, &d.Source, &d.CreatedAt, &d.IsQueried, &d.Priority, &d.LastQueryTime, &d.LastQueryPlatform, &d.AssetType)
	return d, err
}

func (s *Store) ListDomains(f DomainFilter, p Page) ([]Domain, int, error) {
	where, args := domainWhere(f)
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM domains d `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	q := `SELECT ` + domainCols + `, g.name FROM domains d JOIN domain_groups g ON g.id = d.group_id ` +
		where + ` ORDER BY d.id LIMIT ? OFFSET ?`
	rows, err := s.db.Query(q, append(args, p.Limit, p.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		var d Domain
		if err := rows.Scan(&d.ID, &d.Domain, &d.GroupID, &d.Source, &d.CreatedAt, &d.IsQueried, &d.Priority,
			&d.LastQueryTime, &d.LastQueryPlatform, &d.AssetType, &d.GroupName); err != nil {
			return nil, 0, err
		}
		out = append(out, d)
	}
	return out, total, rows.Err()
}

func domainWhere(f DomainFilter) (string, []any) {
	conds := []string{"1=1"}
	var args []any
	if f.GroupID > 0 {
		conds = append(conds, "d.group_id = ?")
		args = append(args, f.GroupID)
	}
	if f.Queried != nil {
		conds = append(conds, "d.is_queried = ?")
		args = append(args, *f.Queried)
	}
	if f.Priority != nil {
		conds = append(conds, "d.priority = ?")
		args = append(args, *f.Priority)
	}
	if f.Q != "" {
		conds = append(conds, "d.domain LIKE ?")
		args = append(args, "%"+strings.ToLower(f.Q)+"%")
	}
	return "WHERE " + strings.Join(conds, " AND "), args
}

// AddDomains 批量导入：逐条规范化、拒 IP、按唯一约束去重。
// 返回新增数、重复数、被拒条目（原文+原因）。
func (s *Store) AddDomains(groupID int64, inputs []string, source string) (added, dup int, rejected []map[string]string, err error) {
	for _, in := range inputs {
		line := strings.TrimSpace(in)
		if line == "" {
			continue
		}
		// 双轨分流（方案 F）：IP/CIDR 形态与域名形态分别校验，asset_type 标记
		at := store_AssetType(line)
		var norm string
		var nerr error
		if at == "ip" || at == "cidr" {
			line2 := strings.TrimSpace(line)
			if strings.Contains(line2, "://") { // URL 形态：提取 host 部分作为 IP 标识
				line2 = line2[strings.Index(line2, "://")+3:]
				if i := strings.IndexAny(line2, "/?#"); i >= 0 {
					line2 = line2[:i]
				}
			}
			line2 = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(line2), "."))
			if nerr = ValidateIPOrCIDR(line2); nerr == nil {
				norm = line2
			}
		} else {
			norm, nerr = normalizeDomain(line)
		}
		if nerr != nil {
			rejected = append(rejected, map[string]string{"input": line, "reason": nerr.Error()})
			continue
		}
		var existID int64
		e := s.db.QueryRow(`SELECT id FROM domains WHERE domain = ?`, norm).Scan(&existID)
		if e == nil {
			dup++
			continue
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return added, dup, rejected, e
		}
		_, ie := s.db.Exec(`INSERT INTO domains (domain, group_id, source, created_at, asset_type) VALUES (?,?,?,?,?)`,
			norm, groupID, source, Now(), at)
		if ie != nil {
			if isUnique(ie) {
				dup++
				continue
			}
			return added, dup, rejected, ie
		}
		added++
	}
	return added, dup, rejected, nil
}

// ImportRow CSV 导入行：仅 domain/group/priority 三列有效，其余列忽略取默认值。
type ImportRow struct {
	Domain   string
	Group    string // 空 = 用 fallbackGroupID
	Priority *int   // nil = 默认 1（中）
}

// ParsePriority 识别 priority 取值：高/中/低 或 2/1/0（大小写、首尾空白容忍）。
// 返回（值, 是否填写, 错误）。空串 = 未填写（present=false）。
func ParsePriority(s string) (int, bool, error) {
	// 剥离 BOM/零宽字符/全角空格与各类空白（Windows Excel 导出的 CSV 常见污染）
	t := strings.ToLower(strings.Trim(strings.TrimSpace(s), "\ufeff\u00a0\u2007\u202f\u3000\u200b\r\n\t"))
	if t == "" {
		return 1, false, nil
	}
	switch t {
	case "高", "2":
		return 2, true, nil
	case "中", "1", "high", "medium", "low":
		return map[string]int{"high": 2, "medium": 1, "low": 0}[t], true, nil
	case "低", "0":
		return 0, true, nil
	default:
		bad := strings.TrimSpace(s)
		if strings.ContainsRune(bad, '\ufffd') || !isPrintableASCIIPlus(bad) {
			return 0, false, fmt.Errorf("priority 取值应为 高/中/低 或 2/1/0；当前值无法按 UTF-8 识别，可能是文件编码问题，请将 CSV 另存为 UTF-8 后重试")
		}
		return 0, false, fmt.Errorf("priority 取值应为 高/中/低 或 2/1/0，收到 %q", bad)
	}
}

// ImportDomains 批量导入：逐行解析组名（不存在自动创建，NOCASE 复用）、
// 规范化域名（拒 IP）、priority 默认中。返回统计与拒绝明细。
func (s *Store) ImportDomains(fallbackGroupID int64, rows []ImportRow, source string) (added, dup int, rejected []map[string]string, groupsCreated []string, err error) {
	rejected = []map[string]string{}
	groupsCreated = []string{}
	for _, r := range rows {
		line := strings.TrimSpace(r.Domain)
		if line == "" {
			continue
		}
		gid := fallbackGroupID
		if gid > 0 {
			var gidExists int64
			if e := s.db.QueryRow(`SELECT id FROM domain_groups WHERE id = ?`, gid).Scan(&gidExists); e != nil {
				rejected = append(rejected, map[string]string{"input": line, "reason": fmt.Sprintf("默认组 %d 不存在", gid)})
				continue
			}
		}
		if r.Group != "" {
			g, existing, gerr := s.CreateGroup(r.Group, "")
			if gerr != nil {
				rejected = append(rejected, map[string]string{"input": line, "reason": "组创建失败: " + gerr.Error()})
				continue
			}
			gid = g.ID
			if !existing {
				groupsCreated = append(groupsCreated, g.Name)
			}
		}
		if gid <= 0 {
			rejected = append(rejected, map[string]string{"input": line, "reason": "未指定所属组（group 列为空且未选择默认组）"})
			continue
		}
		at := store_AssetType(line)
		var norm string
		var nerr error
		if at == "ip" || at == "cidr" {
			line2 := strings.TrimSpace(line)
			if strings.Contains(line2, "://") {
				line2 = line2[strings.Index(line2, "://")+3:]
				if i := strings.IndexAny(line2, "/?#"); i >= 0 {
					line2 = line2[:i]
				}
			}
			line2 = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(line2), "."))
			if nerr = ValidateIPOrCIDR(line2); nerr == nil {
				norm = line2
			}
		} else {
			norm, nerr = normalizeDomain(line)
		}
		if nerr != nil {
			rejected = append(rejected, map[string]string{"input": line, "reason": nerr.Error()})
			continue
		}
		prio := 1
		if r.Priority != nil {
			prio = *r.Priority
		}
		var existID int64
		e := s.db.QueryRow(`SELECT id FROM domains WHERE domain = ?`, norm).Scan(&existID)
		if e == nil {
			dup++
			continue
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return added, dup, rejected, groupsCreated, e
		}
		_, ie := s.db.Exec(`INSERT INTO domains (domain, group_id, source, created_at, priority, asset_type) VALUES (?,?,?,?,?,?)`,
			norm, gid, source, Now(), prio, at)
		if ie != nil {
			if isUnique(ie) {
				dup++
				continue
			}
			return added, dup, rejected, groupsCreated, ie
		}
		added++
	}
	return added, dup, rejected, groupsCreated, nil
}

// BatchOp 批量操作类型。
type BatchOp string

const (
	BatchSetPriority BatchOp = "set_priority" // 批量改优先级
	BatchMoveGroup   BatchOp = "move_group"   // 批量换组
	BatchDelete      BatchOp = "delete"       // 批量删除
	BatchBlacklist   BatchOp = "blacklist"    // 批量加入黑名单
)

// BatchDomains 对选中域名执行批量操作（事务）。
// 返回成功数与失败明细（id → 原因）。
func (s *Store) BatchDomains(op BatchOp, ids []int64, groupID *int64, priority *int) (int, []map[string]any, error) {
	ok, failed := 0, []map[string]any{}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		var berr error
		switch op {
		case BatchSetPriority:
			if priority == nil {
				return 0, nil, fmt.Errorf("缺少 priority 参数")
			}
			_, berr = tx.Exec(`UPDATE domains SET priority = ? WHERE id = ?`, *priority, id)
		case BatchMoveGroup:
			if groupID == nil {
				return 0, nil, fmt.Errorf("缺少 group_id 参数")
			}
			_, berr = tx.Exec(`UPDATE domains SET group_id = ? WHERE id = ?`, *groupID, id)
		case BatchDelete:
			_, berr = tx.Exec(`DELETE FROM domains WHERE id = ?`, id)
		case BatchBlacklist:
			// 黑名单行按域名值加入（大小写敏感唯一）；先查域名值
			var dom string
			if e := tx.QueryRow(`SELECT domain FROM domains WHERE id = ?`, id).Scan(&dom); e != nil {
				berr = e
				break
			}
			if _, e := tx.Exec(`INSERT OR IGNORE INTO blacklist (value, created_at) VALUES (?, ?)`, dom, Now()); e != nil {
				berr = e
			}
		default:
			return 0, nil, fmt.Errorf("未知操作 %s", op)
		}
		if berr != nil {
			failed = append(failed, map[string]any{"id": id, "reason": berr.Error()})
			continue
		}
		ok++
	}
	if err := tx.Commit(); err != nil {
		return 0, nil, err
	}
	return ok, failed, nil
}

func (s *Store) UpdateDomain(id int64, groupID *int64, priority *int) error {
	if groupID != nil {
		if _, err := s.db.Exec(`UPDATE domains SET group_id = ? WHERE id = ?`, *groupID, id); err != nil {
			return err
		}
	}
	if priority != nil {
		if _, err := s.db.Exec(`UPDATE domains SET priority = ? WHERE id = ?`, *priority, id); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DeleteDomain(id int64) error {
	res, err := s.db.Exec(`DELETE FROM domains WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return nil
}

// 待查询队列（DATABASE.md §5）：排除黑名单后按优先级高→低、id 升序。
// Key 切换/每轮扫描开始时必须调用本方法现查，不得沿用内存旧列表。
func (s *Store) PendingDomains(groupID int64) ([]Domain, error) {
	q := `SELECT ` + domainCols + ` FROM domains d
		WHERE d.is_queried = 0
		  AND d.domain NOT IN (SELECT lower(trim(value)) FROM blacklist)`
	args := []any{}
	if groupID > 0 {
		q += ` AND d.group_id = ?`
		args = append(args, groupID)
	}
	q += ` ORDER BY d.priority DESC, d.id`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Domain{}
	for rows.Next() {
		d, err := scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// ResetGroupQueried 整组域名 is_queried 归 0（重新扫描触发时调用）。
// 保留 last_query_time/last_query_platform 作为上次查询留痕，不删除。
func (s *Store) ResetGroupQueried(groupID int64) (int64, error) {
	res, err := s.db.Exec(`UPDATE domains SET is_queried = 0 WHERE group_id = ? AND is_queried = 1`, groupID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// MarkQueried 查询成功后同一条 UPDATE 回写状态。
func (s *Store) MarkQueried(domainID int64, platform string) error {
	_, err := s.db.Exec(`UPDATE domains SET is_queried = 1, last_query_time = ?, last_query_platform = ? WHERE id = ?`,
		Now(), platform, domainID)
	return err
}

// ---------- API Key ----------

func (s *Store) ListKeys() ([]APIKey, error) {
	rows, err := s.db.Query(`SELECT id, name, token, platform, sort_order, enabled, max_credit, used_credit, created_at FROM api_keys ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Token, &k.Platform, &k.SortOrder, &k.Enabled, &k.MaxCredit, &k.UsedCredit, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// UsableKeys 启用且未达积分上限的 Key（§4.3 入选条件）。
func (s *Store) UsableKeys() ([]APIKey, error) {
	rows, err := s.db.Query(`SELECT id, name, token, platform, sort_order, enabled, max_credit, used_credit, created_at
		FROM api_keys WHERE enabled = 1 AND (max_credit IS NULL OR used_credit < max_credit)
		ORDER BY sort_order, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APIKey{}
	for rows.Next() {
		var k APIKey
		if err := rows.Scan(&k.ID, &k.Name, &k.Token, &k.Platform, &k.SortOrder, &k.Enabled, &k.MaxCredit, &k.UsedCredit, &k.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) CreateKey(name, token, platform string, sortOrder, enabled int, maxCredit *int64) (APIKey, error) {
	now := Now()
	res, err := s.db.Exec(`INSERT INTO api_keys (name, token, platform, sort_order, enabled, max_credit, used_credit, created_at)
		VALUES (?,?,?,?,?,?,0,?)`, name, token, platform, sortOrder, enabled, maxCredit, now)
	if err != nil {
		if isUnique(err) {
			return APIKey{}, fmt.Errorf("token 已存在")
		}
		return APIKey{}, err
	}
	id, _ := res.LastInsertId()
	return APIKey{ID: id, Name: name, Token: token, Platform: platform, SortOrder: sortOrder, Enabled: enabled, MaxCredit: maxCredit, CreatedAt: now}, nil
}

func (s *Store) UpdateKey(id int64, name, platform, token *string, sortOrder, enabled *int, maxCredit **int64) error {
	k := map[string]any{}
	if name != nil {
		k["name"] = *name
	}
	if token != nil && *token != "" {
		k["token"] = *token
	}
	if platform != nil {
		k["platform"] = *platform
	}
	if sortOrder != nil {
		k["sort_order"] = *sortOrder
	}
	if enabled != nil {
		k["enabled"] = *enabled
	}
	if maxCredit != nil {
		k["max_credit"] = *maxCredit
	}
	if len(k) == 0 {
		return nil
	}
	var sets []string
	var args []any
	for c, v := range k {
		sets = append(sets, c+" = ?")
		args = append(args, v)
	}
	args = append(args, id)
	_, err := s.db.Exec(`UPDATE api_keys SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	return err
}

func (s *Store) DeleteKey(id int64) error {
	res, err := s.db.Exec(`DELETE FROM api_keys WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return nil
}

// AddUsedCredit 每轮结束后累加消耗。
func (s *Store) AddUsedCredit(keyID int64, used int64) error {
	if keyID <= 0 || used <= 0 {
		return nil
	}
	_, err := s.db.Exec(`UPDATE api_keys SET used_credit = used_credit + ? WHERE id = ?`, used, keyID)
	return err
}

func (s *Store) ResetUsedCredit(keyID int64) error {
	res, err := s.db.Exec(`UPDATE api_keys SET used_credit = 0 WHERE id = ?`, keyID)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return nil
}

// ---------- 黑名单 ----------

// ListBlacklist q 非空时按子串过滤（大小写不敏感）。
func (s *Store) ListBlacklist(q string) ([]BlacklistItem, error) {
	query := `SELECT id, value, created_at FROM blacklist`
	var args []any
	if q != "" {
		query += ` WHERE lower(value) LIKE ?`
		args = append(args, "%"+strings.ToLower(q)+"%")
	}
	query += ` ORDER BY id`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []BlacklistItem{}
	for rows.Next() {
		var b BlacklistItem
		if err := rows.Scan(&b.ID, &b.Value, &b.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// BatchDeleteBlacklist 批量解除黑名单（按 id），事务；返回成功数与失败明细。
func (s *Store) BatchDeleteBlacklist(ids []int64) (int, []map[string]any, error) {
	ok, failed := 0, []map[string]any{}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, nil, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		res, e := tx.Exec(`DELETE FROM blacklist WHERE id = ?`, id)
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

// ClearBlacklist 清空全部黑名单，返回删除条数。
func (s *Store) ClearBlacklist() (int64, error) {
	res, err := s.db.Exec(`DELETE FROM blacklist`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) AddBlacklist(value string) (BlacklistItem, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return BlacklistItem{}, false, fmt.Errorf("黑名单值不能为空")
	}
	var b BlacklistItem
	err := s.db.QueryRow(`SELECT id, value, created_at FROM blacklist WHERE value = ?`, value).Scan(&b.ID, &b.Value, &b.CreatedAt)
	if err == nil {
		return b, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return BlacklistItem{}, false, err
	}
	now := Now()
	res, err := s.db.Exec(`INSERT INTO blacklist (value, created_at) VALUES (?,?)`, value, now)
	if err != nil {
		return BlacklistItem{}, false, err
	}
	id, _ := res.LastInsertId()
	return BlacklistItem{ID: id, Value: value, CreatedAt: now}, false, nil
}

func (s *Store) DeleteBlacklist(id int64) error {
	res, err := s.db.Exec(`DELETE FROM blacklist WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if ra, _ := res.RowsAffected(); ra == 0 {
		return ErrNotFound
	}
	return nil
}

// isPrintableASCIIPlus 值是否可正常展示（无替换符/控制字符）。
func isPrintableASCIIPlus(s string) bool {
	for _, r := range s {
		if r == '\ufffd' || (r < 0x20 && r != '\n') {
			return false
		}
	}
	return true
}

// store_AssetType 包内别名（供 AddDomains 双轨分流调用）。
func store_AssetType(raw string) string { return AssetType(raw) }
