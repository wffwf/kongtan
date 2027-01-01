package quake

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	searchURL = "https://quake.360.net/api/v3/search/quake_service"
	scrollURL = "https://quake.360.net/api/v3/scroll/quake_service"
	userURL   = "https://quake.360.net/api/v3/user/info"
)

// baseURLs 按 QUAKE_BASE_URL 环境变量覆盖（仅测试/代理场景，默认官方地址）。
func baseURLs() (search, scroll, user string) {
	search, scroll, user = searchURL, scrollURL, userURL
	if base := strings.TrimRight(os.Getenv("QUAKE_BASE_URL"), "/"); base != "" {
		search = base + "/api/v3/search/quake_service"
		scroll = base + "/api/v3/scroll/quake_service"
		user = base + "/api/v3/user/info"
	}
	return
}

// Client Quake 360 API 客户端（scroll 深度查询 / search 计数 / user/info 余额）。
type Client struct {
	HTTP       *http.Client
	Throttle   *RateLimiter // API 请求节流（q3005 预防）
	searchURL2 string
	scrollURL2 string
	userURL2   string
}

func New() *Client {
	search, scroll, user := baseURLs()
	return &Client{
		HTTP:       &http.Client{Timeout: 60 * time.Second},
		Throttle:   NewRateLimiter(1100 * time.Millisecond), // 默认 ~0.9 req/s，按用户等级可调
		searchURL2: search,
		scrollURL2: scroll,
		userURL2:   user,
	}
}

// APIError 平台业务错误（code != 0），如 q3007 积分不足。
// ErrCode 为从 message/code 中提取的 Quake 错误码（如 "q5000"/"q3007"/"u3009"）；数字码为空。
type APIError struct {
	Code    int
	ErrCode string
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("%s (code=%d)", e.Message, e.Code) }

// Quake 文档已知错误码（01-使用说明.md）：按处理策略分组。
var (
	// 确定性错误：重试无用、换 Key 也无用 → 跳过该域名继续队列
	quakeFatalCodes = map[string]bool{
		"q3004": true, // 验证码验证错误
		"q3011": true, // 用户缺少必要权限（账号级，与 Key 无关）
		"q3015": true, // 查询语句解析错误
		"q3017": true, // 暂不支持该字段查询
		"u3009": true, // 缺少请求参数
		"u3010": true, // 参数类型错误
	}
)

// IsServerError 判断是否 Quake 服务端错误（q5xxx 族 / "内部服务器发生错误"）。
// 服务端瞬时故障与 Key 无关 → 应退避重试，不回退。
func IsServerError(err error) bool {
	ae, ok := err.(*APIError)
	if !ok {
		return false
	}
	if strings.HasPrefix(ae.ErrCode, "q5") {
		return true
	}
	return strings.Contains(ae.Message, "内部服务器") || strings.Contains(ae.Message, "服务器发生错误")
}

// IsFatalCode 判断是否确定性错误码（q3004/q3011/q3015/q3017/u3009/u3010）。
// 此类错误重试与回退均无用 → 跳过该域名继续队列。
func IsFatalCode(err error) bool {
	ae, ok := err.(*APIError)
	if !ok {
		return false
	}
	return quakeFatalCodes[ae.ErrCode]
}

// IsInsufficientCredit 判断是否积分不足（q3007）。
func IsInsufficientCredit(err error) bool {
	ae, ok := err.(*APIError)
	return ok && strings.Contains(ae.Message, "积分不足")
}

// IsRateLimited 判断是否触发平台限速（q3005 访问已被限速）。
// 限速是 Key 无关的全局状态，不应触发 Key 回退，应等待后重试。
func IsRateLimited(err error) bool {
	ae, ok := err.(*APIError)
	if !ok {
		return false
	}
	return strings.Contains(ae.Message, "q3005") || strings.Contains(ae.Message, "限速") ||
		strings.Contains(ae.Message, "验证码")
}

// IsTemporary 判断是否临时性错误（限速、5xx、网络超时）：可等待重试，不是 Key 故障。
func IsTemporary(err error) bool {
	if IsRateLimited(err) {
		return true
	}
	if ae, ok := err.(*APIError); ok {
		// 平台 5xx 类错误码（如 q5xx）或服务端繁忙
		return strings.Contains(ae.Message, "繁忙") || strings.Contains(ae.Message, "超时") ||
			strings.Contains(ae.Message, "稍后")
	}
	if se, ok := err.(interface{ Timeout() bool }); ok && se.Timeout() {
		return true
	}
	if he, ok := err.(*HTTPError); ok {
		return he.IsServerSide()
	}
	// 网络层错误（连接失败/超时/DNS）视为临时
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	if strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "i/o timeout") ||
		strings.Contains(err.Error(), "EOF") || strings.Contains(err.Error(), "proxyconnect") {
		return true
	}
	return false
}

// RateLimiter 请求节流：两次 API 请求之间的最小间隔（防 q3005）。
type RateLimiter struct {
	mu       sync.Mutex
	interval time.Duration
	last     time.Time
}

func NewRateLimiter(interval time.Duration) *RateLimiter {
	if interval < 0 {
		interval = 0
	}
	return &RateLimiter{interval: interval}
}

// Wait 阻塞到距上次请求已过 interval。
func (r *RateLimiter) Wait() {
	if r.interval <= 0 {
		return
	}
	r.mu.Lock()
	wait := r.interval - time.Since(r.last)
	r.last = time.Now()
	r.mu.Unlock()
	if wait > 0 {
		time.Sleep(wait)
	}
}

// FlexCode 兼容 Quake 响应中 code 的任意 JSON 形态：
// 数字 0 / 字符串 "0" / 字符串 "q3007"（字母错误码）都不会导致整体解析失败。
type FlexCode string

// UnmarshalJSON 兼容数字（0 / -1）与字符串（"0" / "q3007"）两种形态。
func (f *FlexCode) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	s = strings.Trim(s, `"`)
	*f = FlexCode(s)
	return nil
}

func (f FlexCode) String() string { return string(f) }

// Int 取整数值；非数字（如 q3007）返回 -1（视为非 0 错误码，原样保留在错误信息里）。
func (f FlexCode) Int() int {
	n, err := strconv.Atoi(strings.TrimSpace(f.String()))
	if err != nil {
		return -1
	}
	return n
}

// baseResp 顶层信封。
// HTTPError 非 200 响应。5xx 视为平台临时故障（可重试），4xx 为确定性错误。
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }

// IsServerSide 判断是否 5xx。
func (e *HTTPError) IsServerSide() bool { return e.Status >= 500 }

type baseResp struct {
	Code    FlexCode        `json:"code"`
	Message string          `json:"message"`
	Meta    json.RawMessage `json:"meta"`
	Data    json.RawMessage `json:"data"`
}

// codeInt 取 code 的整数值；无法转数字视为 -1（非 0，错误）。
func (b *baseResp) codeInt() int { return b.Code.Int() }

func (c *Client) post(url, token string, body any) (*baseResp, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, url, strings.NewReader(string(b)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-QuakeToken", token)
	req.Header.Set("Content-Type", "application/json")
	return c.do(req)
}

func (c *Client) get(url, token string) (*baseResp, error) {
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-QuakeToken", token)
	return c.do(req)
}

func (c *Client) do(req *http.Request) (*baseResp, error) {
	if c.Throttle != nil {
		c.Throttle.Wait()
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Body: truncate(string(raw), 200)}
	}
	var br baseResp
	if err := json.Unmarshal(raw, &br); err != nil {
		// 兜底：顶层解析失败时尽量把平台原始信息带出来，便于定位（截断）
		return nil, fmt.Errorf("响应解析失败: %w; 原始: %s", err, truncate(string(raw), 300))
	}
	if ci := br.codeInt(); ci != 0 {
		if ci == -1 && br.Code.String() != "" {
			// 字母错误码（如 q3007/q5000）：原样保留进 ErrCode
			return nil, &APIError{Code: -1, ErrCode: br.Code.String(), Message: br.Message + " [" + br.Code.String() + "]"}
		}
		return nil, &APIError{Code: ci, Message: br.Message}
	}
	return &br, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// ---------- 计数预检（quake_count_demo 对齐） ----------

type CountResult struct {
	Total int64
}

// Count 实时查询命中总数：search 接口 size=1，取 meta.pagination.total。
// start/end 为空字符串时不传窗口参数（全量）。
func (c *Client) Count(token, domain string, start, end string, assetType ...string) (CountResult, error) {
	var out CountResult
	at := "domain"
	if len(assetType) > 0 && assetType[0] != "" {
		at = assetType[0]
	}
	body := map[string]any{
		"query": BuildQueryFor(at, domain),
		"start": 0,
		"size":  1,
	}
	if start != "" {
		body["start_time"] = start
		body["end_time"] = end
	}
	br, err := c.post(c.searchURL2, token, body)
	if err != nil {
		return out, err
	}
	var meta struct {
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	if len(br.Meta) > 0 {
		if err := json.Unmarshal(br.Meta, &meta); err != nil {
			return out, fmt.Errorf("meta 解析失败: %w", err)
		}
	}
	out.Total = meta.Pagination.Total
	return out, nil
}

// ---------- 深度查询（quake_fetch_demo::fetch_all 对齐） ----------

// Record Quake 服务数据原始记录（字段提取在 engine 做，这里保原始 JSON）。
type Record = map[string]any

type ScrollPage struct {
	Records      []Record
	PaginationID string // 下一页游标（可能为空）
}

// ScrollFirst 发起深度查询首页。start/end 为空字符串时不传窗口参数。
// limit>0 时 size 收缩为 min(size, limit)。
func (c *Client) ScrollFirst(token, domain string, size int, start, end string, limit int, assetType ...string) (ScrollPage, error) {
	at := "domain"
	if len(assetType) > 0 && assetType[0] != "" {
		at = assetType[0]
	}
	body := map[string]any{
		"query": BuildQueryFor(at, domain),
		"size":  clampSize(size, limit),
	}
	if start != "" {
		body["start_time"] = start
		body["end_time"] = end
	}
	return c.scroll(token, body)
}

// ScrollNext 携带 pagination_id 取下一页；除游标外参数不可变（body 即上一页原样 base+截断 size）。
func (c *Client) ScrollNext(token string, body map[string]any, paginationID string) (ScrollPage, error) {
	b := make(map[string]any, len(body)+1)
	for k, v := range body {
		b[k] = v
	}
	b["pagination_id"] = paginationID
	return c.scroll(token, b)
}

func (c *Client) scroll(token string, body map[string]any) (ScrollPage, error) {
	var out ScrollPage
	br, err := c.post(c.scrollURL2, token, body)
	if err != nil {
		return out, err
	}
	if len(br.Data) > 0 {
		if err := json.Unmarshal(br.Data, &out.Records); err != nil {
			return out, fmt.Errorf("data 解析失败: %w", err)
		}
	}
	var meta struct {
		PaginationID string `json:"pagination_id"`
	}
	if len(br.Meta) > 0 {
		_ = json.Unmarshal(br.Meta, &meta)
	}
	out.PaginationID = meta.PaginationID
	return out, nil
}

func clampSize(size, limit int) int {
	if limit > 0 && size > limit {
		return limit
	}
	if size < 1 {
		return 1
	}
	return size
}

// BuildQuery 拼 Quake 查询语句：domain: "example.com"（与参考 demo 一致）。
func BuildQuery(domain string) string {
	d := strings.TrimSpace(domain)
	d = strings.Trim(d, `"'`)
	return fmt.Sprintf("domain: %q", d)
}

// BuildQueryFor 按 asset_type 分流：domain → domain: "x"；ip/cidr → ip: "x"（Quake 原生支持 CIDR）。
func BuildQueryFor(assetType, asset string) string {
	a := strings.TrimSpace(asset)
	a = strings.Trim(a, `"`)
	if assetType == "ip" || assetType == "cidr" {
		return fmt.Sprintf("ip: %q", a)
	}
	return BuildQuery(a)
}

// ---------- 余额（quake_credit_demo 对齐） ----------

type CreditInfo struct {
	Credit           int64  `json:"credit"`
	PersistentCredit int64  `json:"persistent_credit"`
	Baned            bool   `json:"baned"`
	Username         string `json:"username"`
	BanStatus        string `json:"ban_status"`
}

func (i CreditInfo) Total() int64 { return i.Credit + i.PersistentCredit }

// UserInfo 查询 Key 的积分余额与状态（免积分）。
func (c *Client) UserInfo(token string) (CreditInfo, error) {
	var out CreditInfo
	br, err := c.get(c.userURL2, token)
	if err != nil {
		return out, err
	}
	var data struct {
		Baned            bool   `json:"baned"`
		Credit           int64  `json:"credit"`
		PersistentCredit int64  `json:"persistent_credit"`
		BanStatus        string `json:"ban_status"`
		User             struct {
			Username string `json:"username"`
		} `json:"user"`
	}
	if len(br.Data) > 0 {
		if err := json.Unmarshal(br.Data, &data); err != nil {
			return out, fmt.Errorf("data 解析失败: %w", err)
		}
	}
	out = CreditInfo{
		Credit:           data.Credit,
		PersistentCredit: data.PersistentCredit,
		Baned:            data.Baned,
		BanStatus:        data.BanStatus,
		Username:         data.User.Username,
	}
	return out, nil
}
