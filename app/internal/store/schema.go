package store

// schema 按 DATABASE.md §2/§3 的 9 表定义，字段、约束、索引不得偏离。
const schema = `
CREATE TABLE IF NOT EXISTS domain_groups (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
    description TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS domains (
    id                  INTEGER PRIMARY KEY AUTOINCREMENT,
    domain              TEXT NOT NULL UNIQUE COLLATE NOCASE,
    group_id            INTEGER NOT NULL REFERENCES domain_groups(id) ON DELETE RESTRICT,
    source              TEXT NOT NULL DEFAULT 'cli',
    created_at          TEXT NOT NULL,
    is_queried          INTEGER NOT NULL DEFAULT 0 CHECK (is_queried IN (0,1)),
    priority            INTEGER NOT NULL DEFAULT 1 CHECK (priority IN (0,1,2)),
    last_query_time     TEXT,
    last_query_platform TEXT,
    asset_type          TEXT NOT NULL DEFAULT 'domain' CHECK (asset_type IN ('domain','ip','cidr'))
);
CREATE INDEX IF NOT EXISTS idx_domains_group       ON domains (group_id, id);
CREATE INDEX IF NOT EXISTS idx_domains_query_state ON domains (is_queried, priority DESC, id);

CREATE TABLE IF NOT EXISTS api_keys (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    token       TEXT NOT NULL UNIQUE,
    platform    TEXT NOT NULL,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
    max_credit  INTEGER CHECK (max_credit IS NULL OR max_credit >= 0),
    used_credit INTEGER NOT NULL DEFAULT 0 CHECK (used_credit >= 0),
    created_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS blacklist (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    value      TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS scan_policy (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    window_days INTEGER,
    page_size   INTEGER NOT NULL DEFAULT 100 CHECK (page_size >= 1),
    max_pages   INTEGER NOT NULL DEFAULT 500 CHECK (max_pages >= 1),
    enabled     INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
    updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    group_id   INTEGER NOT NULL REFERENCES domain_groups(id) ON DELETE CASCADE,
    policy_id  INTEGER REFERENCES scan_policy(id),
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS schedules (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    task_id       INTEGER NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    task_name     TEXT NOT NULL,
    run_at        TEXT,
    interval_days INTEGER NOT NULL DEFAULT 0 CHECK (interval_days >= 0),
    status        INTEGER NOT NULL DEFAULT 0 CHECK (status IN (0,1,2,3)),
    remark        TEXT,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS query_history (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    domain_id      INTEGER NOT NULL REFERENCES domains(id),
    task_id        INTEGER REFERENCES tasks(id),
    schedule_id    INTEGER REFERENCES schedules(id),
    platform       TEXT NOT NULL,
    key_id         INTEGER REFERENCES api_keys(id),
    window_start   TEXT,
    window_end     TEXT,
    reported_total INTEGER,
    fetched_count  INTEGER NOT NULL,
    new_count      INTEGER NOT NULL,
    cost           INTEGER,
    status         INTEGER NOT NULL CHECK (status IN (0,1,2)),
    error          TEXT,
    started_at     TEXT NOT NULL,
    finished_at    TEXT,
    remark         TEXT,
    raw_path       TEXT,
    raw_size       INTEGER,
    raw_sha256     TEXT,
    created_at     TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_query_history_domain   ON query_history (domain_id, started_at);
CREATE INDEX IF NOT EXISTS idx_query_history_schedule ON query_history (schedule_id);

CREATE TABLE IF NOT EXISTS query_results (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    domain_id    INTEGER NOT NULL REFERENCES domains(id),
    history_id   INTEGER REFERENCES query_history(id),
    url          TEXT,
    host         TEXT,
    ip           TEXT,
    port         INTEGER,
    service_name TEXT,
    status_code  INTEGER,
    title        TEXT,
    licence      TEXT,
    unit         TEXT,
    country_cn   TEXT,
    province_cn  TEXT,
    created_at   TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_query_results_domain ON query_results (domain_id, id);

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

CREATE TABLE IF NOT EXISTS mcp_config (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    token      TEXT NOT NULL UNIQUE,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
`
