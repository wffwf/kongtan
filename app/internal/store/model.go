package store

// 模型定义：字段与 DATABASE.md §2 各表一一对应。时间一律 UTC ISO8601 文本。

type DomainGroup struct {
	ID           int64  `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	CreatedAt    string `json:"created_at"`
	DomainCount  int64  `json:"domain_count"`
	QueriedCount int64  `json:"queried_count"`
	BlockedCount int64  `json:"blocked_count"` // 在黑名单中的域名数（不参与待查询队列）
}

type Domain struct {
	ID                int64   `json:"id"`
	Domain            string  `json:"domain"`
	AssetType         string  `json:"asset_type"`
	GroupID           int64   `json:"group_id"`
	GroupName         string  `json:"group_name,omitempty"`
	Source            string  `json:"source"`
	CreatedAt         string  `json:"created_at"`
	IsQueried         int     `json:"is_queried"`
	Priority          int     `json:"priority"`
	LastQueryTime     *string `json:"last_query_time"`
	LastQueryPlatform *string `json:"last_query_platform"`
}

type APIKey struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Token      string `json:"token"`
	Platform   string `json:"platform"`
	SortOrder  int    `json:"sort_order"`
	Enabled    int    `json:"enabled"`
	MaxCredit  *int64 `json:"max_credit"`
	UsedCredit int64  `json:"used_credit"`
	CreatedAt  string `json:"created_at"`
}

type BlacklistItem struct {
	ID        int64  `json:"id"`
	Value     string `json:"value"`
	CreatedAt string `json:"created_at"`
}

type ScanPolicy struct {
	ID         int64  `json:"id"`
	WindowDays *int64 `json:"window_days"`
	PageSize   int    `json:"page_size"`
	MaxPages   int    `json:"max_pages"`
	Enabled    int    `json:"enabled"`
	UpdatedAt  string `json:"updated_at"`
}

type Task struct {
	ID        int64  `json:"id"`
	GroupID   int64  `json:"group_id"`
	GroupName string `json:"group_name,omitempty"`
	PolicyID  *int64 `json:"policy_id"`
	CreatedAt string `json:"created_at"`
}

type Schedule struct {
	ID           int64   `json:"id"`
	TaskID       int64   `json:"task_id"`
	TaskName     string  `json:"task_name"`
	GroupID      int64   `json:"group_id"`
	GroupName    string  `json:"group_name,omitempty"`
	RunAt        *string `json:"run_at"`
	IntervalDays int     `json:"interval_days"`
	Status       int     `json:"status"`
	Remark       *string `json:"remark"`
	CreatedAt    string  `json:"created_at"`
	UpdatedAt    string  `json:"updated_at"`
}

type QueryHistory struct {
	ID            int64   `json:"id"`
	DomainID      int64   `json:"domain_id"`
	DomainName    string  `json:"domain_name,omitempty"`
	GroupName     string  `json:"group_name,omitempty"`
	TaskID        *int64  `json:"task_id"`
	ScheduleID    *int64  `json:"schedule_id"`
	Platform      string  `json:"platform"`
	KeyID         *int64  `json:"key_id"`
	KeyName       string  `json:"key_name,omitempty"`
	WindowStart   *string `json:"window_start"`
	WindowEnd     *string `json:"window_end"`
	ReportedTotal *int64  `json:"reported_total"`
	FetchedCount  int     `json:"fetched_count"`
	NewCount      int     `json:"new_count"`
	Cost          *int64  `json:"cost"`
	Status        int     `json:"status"`
	Error         *string `json:"error"`
	StartedAt     string  `json:"started_at"`
	FinishedAt    *string `json:"finished_at"`
	Remark        *string `json:"remark"`
	RawPath       *string `json:"raw_path"`
	RawSize       *int64  `json:"raw_size"`
	RawSha256     *string `json:"raw_sha256"`
	CreatedAt     string  `json:"created_at"`
}

type QueryResult struct {
	ID          int64   `json:"id"`
	DomainID    int64   `json:"domain_id"`
	DomainName  string  `json:"domain_name,omitempty"`
	GroupName   string  `json:"group_name,omitempty"`
	HistoryID   *int64  `json:"history_id"`
	URL         *string `json:"url"`
	Host        *string `json:"host"`
	IP          *string `json:"ip"`
	Port        *int64  `json:"port"`
	ServiceName *string `json:"service_name"`
	StatusCode  *int64  `json:"status_code"`
	Title       *string `json:"title"`
	Licence     *string `json:"licence"`
	Unit        *string `json:"unit"`
	CountryCN   *string `json:"country_cn"`
	ProvinceCN  *string `json:"province_cn"`
	CreatedAt   string  `json:"created_at"`
}

// OtherAsset 人工录入的其他资产。
type OtherAsset struct {
	ID        int64  `json:"id"`
	GroupID   int64  `json:"group_id"`
	GroupName string `json:"group_name,omitempty"`
	URL       string `json:"url"`
	Host      string `json:"host"`
	FirstSeen string `json:"first_seen"`
	LastSeen  string `json:"last_seen"`
}

// Page 分页查询通用入参。
type Page struct {
	Limit  int
	Offset int
}
