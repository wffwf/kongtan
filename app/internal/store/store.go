package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite" // 纯 Go SQLite 驱动（免 CGO，支持交叉编译）
)

// Store 是 SQLite 数据访问层（internal/store 接口化，未来可换实现）。
type Store struct {
	db *sql.DB
}

// Open 打开（必要时创建）数据库，启用 WAL 与外键，执行 schema 初始化，
// 并在 scan_policy 为空时插入默认全局策略（page_size=100、max_pages=500）。
func Open(path string) (*Store, error) {
	// modernc 驱动：busy_timeout(等待锁) + WAL；外键每个连接单独开
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite 单写者，串行化写连接避免 SQLITE_BUSY
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("init schema: %w", err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys = ON`); err != nil {
		db.Close()
		return nil, err
	}
	if err := migrateSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM scan_policy`).Scan(&n); err != nil {
		db.Close()
		return nil, err
	}
	if n == 0 {
		now := Now()
		if _, err := db.Exec(`INSERT INTO scan_policy (page_size, max_pages, enabled, updated_at) VALUES (100, 500, 1, ?)`, now); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) Close() error { return s.db.Close() }

// Now 返回 UTC ISO8601 文本（库内时间统一格式）。
func Now() string { return time.Now().UTC().Format("2006-01-02T15:04:05Z") }

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func isFKRestrict(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "FOREIGN KEY constraint failed") ||
		strings.Contains(err.Error(), "constraint failed"))
}

// linkResourcesDDL v3 新增的资源线索表（幂等执行）。
const linkResourcesDDL = `
CREATE TABLE IF NOT EXISTS link_resources (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    domain_id   INTEGER NOT NULL REFERENCES domains(id),
    history_id  INTEGER NOT NULL REFERENCES query_history(id),
    source_url  TEXT,
    category    TEXT NOT NULL,
    url         TEXT NOT NULL,
    is_inner    INTEGER,
    first_seen  TEXT NOT NULL,
    last_seen   TEXT NOT NULL,
    UNIQUE(domain_id, source_url, category, url)
);
CREATE INDEX IF NOT EXISTS idx_link_resources_domain ON link_resources (domain_id, id);
`

// mcpConfigDDL v5 新增的 MCP 配置表（幂等执行）。
const mcpConfigDDL = `
CREATE TABLE IF NOT EXISTS mcp_config (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token      TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`

// otherAssetsDDL v4 新增的人工资产表（幂等执行）。
const otherAssetsDDL = `
CREATE TABLE IF NOT EXISTS other_assets (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id   INTEGER NOT NULL REFERENCES domain_groups(id) ON DELETE CASCADE,
    url        TEXT NOT NULL,
    host       TEXT NOT NULL,
    first_seen TEXT NOT NULL,
    last_seen  TEXT NOT NULL,
    UNIQUE(group_id, url)
);
CREATE INDEX IF NOT EXISTS idx_other_assets_group ON other_assets (group_id, id);
`

// migrateSchema 幂等迁移：v0→v1 取消 domains 表级 CHECK
// （is_queried=0 OR last_query_time/platform 非空）。
// 该约束与"重新扫描整组"功能冲突：整组重查前需要把 is_queried 批量归 0，
// 归 0 时保留 last_query_time/platform 作为上次查询留痕。
func migrateSchema(db *sql.DB) error {
	var ver int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		return err
	}
	if ver >= 5 {
		return nil
	}
	if ver >= 4 && ver < 5 {
		// v4→v5：加 mcp_config 表
		if _, err := db.Exec(mcpConfigDDL); err != nil {
			return fmt.Errorf("v5 mcp_config: %w", err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 5`); err != nil {
			return fmt.Errorf("user_version=5: %w", err)
		}
		return nil
	}
	if ver >= 4 {
		return nil
	}
	if ver >= 3 && ver < 4 {
		// v3→v4：加 other_assets 人工资产表（CREATE IF NOT EXISTS 幂等）
		if _, err := db.Exec(otherAssetsDDL); err != nil {
			return fmt.Errorf("v4 other_assets: %w", err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 4`); err != nil {
			return fmt.Errorf("user_version=4: %w", err)
		}
		return nil
	}
	if ver >= 3 {
		return nil
	}
	if ver >= 2 && ver < 3 {
		// v2→v3：加 link_resources 资源线索表（CREATE IF NOT EXISTS 幂等）
		if _, err := db.Exec(linkResourcesDDL); err != nil {
			return fmt.Errorf("v3 link_resources: %w", err)
		}
		if _, err := db.Exec(`PRAGMA user_version = 3`); err != nil {
			return fmt.Errorf("user_version=3: %w", err)
		}
		return nil
	}
	if ver < 1 {
		// v0→v1 先走旧迁移（取消 domains CHECK），随后统一到 v2
	}
	if ver >= 1 && ver < 2 {
		// v1→v2：query_history 加原始响应归档三列
		for _, col := range []string{
			`ALTER TABLE query_history ADD COLUMN raw_path TEXT`,
			`ALTER TABLE query_history ADD COLUMN raw_size INTEGER`,
			`ALTER TABLE query_history ADD COLUMN raw_sha256 TEXT`,
		} {
			if _, err := db.Exec(col); err != nil {
				if !strings.Contains(err.Error(), "duplicate column name") {
					return fmt.Errorf("%q: %w", col, err)
				}
			}
		}
		if _, err := db.Exec(`PRAGMA user_version = 2`); err != nil {
			return fmt.Errorf("user_version=2: %w", err)
		}
		return nil
	}
	// 先清理上次失败迁移可能残留的临时表（正常不应存在，防御损坏/中断场景）
	if _, err := db.Exec(`DROP TABLE IF EXISTS domains_new`); err != nil {
		return fmt.Errorf("清理 domains_new: %w", err)
	}
	// 迁移整体包进事务：任何一步失败全部回滚，不留半成品状态
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// 列级补齐：更老的库 api_keys 可能缺 max_credit/used_credit（ALTER ADD COLUMN 幂等由错误忽略处理）
	for _, col := range []string{
		`ALTER TABLE api_keys ADD COLUMN max_credit INTEGER CHECK (max_credit IS NULL OR max_credit >= 0)`,
		`ALTER TABLE api_keys ADD COLUMN used_credit INTEGER NOT NULL DEFAULT 0 CHECK (used_credit >= 0)`,
	} {
		if _, err := tx.Exec(col); err != nil {
			// 列已存在时忽略（duplicate column name）
			if !strings.Contains(err.Error(), "duplicate column name") {
				return fmt.Errorf("%q: %w", col, err)
			}
		}
	}
	stmts := []string{
		`CREATE TABLE domains_new (
			id                  INTEGER PRIMARY KEY AUTOINCREMENT,
			domain              TEXT NOT NULL UNIQUE COLLATE NOCASE,
			group_id            INTEGER NOT NULL REFERENCES domain_groups(id) ON DELETE RESTRICT,
			source              TEXT NOT NULL DEFAULT 'cli',
			created_at          TEXT NOT NULL,
			is_queried          INTEGER NOT NULL DEFAULT 0 CHECK (is_queried IN (0,1)),
			priority            INTEGER NOT NULL DEFAULT 1 CHECK (priority IN (0,1,2)),
			last_query_time     TEXT,
			last_query_platform TEXT
		)`,
		`INSERT INTO domains_new SELECT id, domain, group_id, source, created_at, is_queried, priority, last_query_time, last_query_platform FROM domains`,
		`DROP TABLE domains`,
		`ALTER TABLE domains_new RENAME TO domains`,
		`CREATE INDEX IF NOT EXISTS idx_domains_group       ON domains (group_id, id)`,
		`CREATE INDEX IF NOT EXISTS idx_domains_query_state ON domains (is_queried, priority DESC, id)`,
	}
	for _, q := range stmts {
		if _, err := tx.Exec(q); err != nil {
			return fmt.Errorf("%q: %w", q, err)
		}
	}
	if _, err := tx.Exec(`PRAGMA user_version = 2`); err != nil {
		return fmt.Errorf("user_version=1: %w", err)
	}
	return tx.Commit()
}

// DB 暴露底层连接（engine 少量跨表查询用；不鼓励广泛使用）。
func (s *Store) DB() *sql.DB { return s.db }
