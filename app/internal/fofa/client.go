// Package fofa FOFA 平台客户端（key-only，对标 reference/fofa_*.py）。
//
// 接口：GET /api/v1/search/all（计数）、/api/v1/search/next（连续翻页）、/api/v1/info/my（余额）。
// 与 Quake 差异：无时间窗参数（start/end 忽略，范围由 full 标志控制）；计费按月度查询次数
// 与返回数量配额（UserInfo 返回 QuotaText）；请求速率官方建议 <2/s（内置节流）。
package fofa

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"kongtan/internal/crawler"
	"kongtan/internal/store"
)

// Client FOFA API 客户端，实现 crawler.Client。
type Client struct {
	HTTP     *http.Client
	Throttle *RateLimiter // API 请求节流（官方建议 <2 req/s）
	search   string
	next     string
	info     string
	// Full 全库标志：false = 一年内（默认）；true = 全部。由扫描策略映射。
	Full bool
}

func New() *Client {
	search, next, info := baseURLs()
	return &Client{
		HTTP:     &http.Client{Timeout: 60 * time.Second},
		Throttle: NewRateLimiter(600 * time.Millisecond), // <2 req/s
		search:   search,
		next:     next,
		info:     info,
	}
}

func baseURLs() (search, next, info string) {
	search, next, info = "https://fofa.info/api/v1/search/all",
		"https://fofa.info/api/v1/search/next",
		"https://fofa.info/api/v1/info/my"
	if b := strings.TrimRight(os.Getenv("FOFA_BASE_URL"), "/"); b != "" {
		search = b + "/api/v1/search/all"
		next = b + "/api/v1/search/next"
		info = b + "/api/v1/info/my"
	}
	return
}

// RateLimiter 请求节流（自适应：遇限速自动放大间隔，成功若干次后逐步回落）。
type RateLimiter struct {
	mu       sync.Mutex
	interval time.Duration // 基础间隔
	current  time.Duration // 当前生效间隔
	last     time.Time
	success  int
}

func NewRateLimiter(interval time.Duration) *RateLimiter {
	if interval < 0 {
		interval = 0
	}
	return &RateLimiter{interval: interval, current: interval}
}

// OnRateLimited 命中限速后调用：当前间隔 ×2（上限 30s），并立即生效。
func (r *RateLimiter) OnRateLimited() {
	r.mu.Lock()
	r.current = r.current * 2
	if r.current > 30*time.Second {
		r.current = 30 * time.Second
	}
	r.success = 0
	r.mu.Unlock()
}

// OnSuccess 请求成功：连续 10 次成功后逐步回落到基础间隔。
func (r *RateLimiter) OnSuccess() {
	r.mu.Lock()
	r.success++
	if r.success >= 10 && r.current > r.interval {
		r.current = r.interval + (r.current-r.interval)/2
		r.success = 0
	}
	r.mu.Unlock()
}

func (r *RateLimiter) Wait() {
	if r.interval <= 0 {
		return
	}
	r.mu.Lock()
	wait := r.current - time.Since(r.last)
	r.last = time.Now()
	r.mu.Unlock()
	if wait > 0 {
		time.Sleep(wait)
	}
}

// ---------- 统一错误 ----------

// APIError 平台业务错误（error=true）。Quake 的限速是 q3005；FOFA 限速无独立码，
// 常见为 "[-104] Access Forbidden"（请求过快）等，统一按消息匹配。
type APIError struct {
	Code    int
	Message string
}

func (e *APIError) Error() string { return fmt.Sprintf("%s (code=%d)", e.Message, e.Code) }

// HTTPError 非 200 响应；5xx 视为临时故障。
type HTTPError struct {
	Status int
	Body   string
}

func (e *HTTPError) Error() string      { return fmt.Sprintf("HTTP %d: %s", e.Status, e.Body) }
func (e *HTTPError) IsServerSide() bool { return e.Status >= 500 }

// IsRateLimited 判断是否限速。FOFA 限速形态：
//   - 业务错误 error=true：[-45012] 请求速度过快（实测）、[-104] Access Forbidden；
//   - HTTP 层：429 Too Many Requests（body 含 45012）。
func IsRateLimited(err error) bool {
	if he, ok := err.(*HTTPError); ok {
		return he.Status == http.StatusTooManyRequests ||
			strings.Contains(he.Body, "45012") || strings.Contains(he.Body, "速度过快")
	}
	ae, ok := err.(*APIError)
	if !ok {
		return false
	}
	return strings.Contains(ae.Message, "45012") || strings.Contains(ae.Message, "速度过快") ||
		strings.Contains(ae.Message, "104") || strings.Contains(ae.Message, "Forbidden") ||
		strings.Contains(ae.Message, "限速") || strings.Contains(ae.Message, "频率")
}

// IsTemporary 判断是否临时性错误（限速/429/5xx/网络），等待重试而非回退。
func IsTemporary(err error) bool {
	if IsRateLimited(err) {
		return true
	}
	var he *HTTPError
	if errors.As(err, &he) {
		return he.IsServerSide()
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	s := err.Error()
	return strings.Contains(s, "connection refused") || strings.Contains(s, "i/o timeout") ||
		strings.Contains(s, "EOF") || strings.Contains(s, "proxyconnect")
}

// ---------- 内部请求 ----------

type apiResp struct {
	Error   bool            `json:"error"`
	Errmsg  string          `json:"errmsg"`
	Message string          `json:"message"`
	Size    int64           `json:"size"`
	Next    string          `json:"next"`
	Results json.RawMessage `json:"results"`
	// info/my 专有
	Username        string          `json:"username"`
	Email           string          `json:"email"`
	FCoin           int64           `json:"fcoin"`
	FofaPoint       int64           `json:"fofa_point"`
	RemainFreePoint int64           `json:"remain_free_point"`
	RemainAPIQuery  int64           `json:"remain_api_query"`
	RemainAPIData   int64           `json:"remain_api_data"`
	IsVip           bool            `json:"isvip"`
	VipLevel        int64           `json:"vip_level"`
	Raw             json.RawMessage `json:"-"`
}

func (c *Client) get(endpoint string, params url.Values) (*apiResp, error) {
	if c.Throttle != nil {
		c.Throttle.Wait()
	}
	req, err := http.NewRequest(http.MethodGet, endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return nil, err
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
	if resp.StatusCode == http.StatusTooManyRequests {
		if c.Throttle != nil {
			c.Throttle.OnRateLimited()
		}
		return nil, &HTTPError{Status: resp.StatusCode, Body: truncate(string(raw), 200)}
	}
	if resp.StatusCode != http.StatusOK {
		return nil, &HTTPError{Status: resp.StatusCode, Body: truncate(string(raw), 200)}
	}
	if c.Throttle != nil {
		c.Throttle.OnSuccess()
	}
	var ar apiResp
	if err := json.Unmarshal(raw, &ar); err != nil {
		return nil, fmt.Errorf("响应解析失败: %w; 原始: %s", err, truncate(string(raw), 300))
	}
	if ar.Error {
		return nil, &APIError{Code: -1, Message: firstNonEmpty(ar.Errmsg, ar.Message, "未知错误")}
	}
	ar.Raw = raw
	return &ar, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

// BuildQuery 拼 FOFA 查询语句：domain="example.com"。
func BuildQuery(domain string) string {
	d := strings.TrimSpace(domain)
	d = strings.Trim(d, `"'`)
	return fmt.Sprintf("domain=%q", d)
}

// BuildQueryFor 按 asset_type 分流：domain → domain="x"；ip/cidr → ip="x"（FOFA 原生支持 CIDR）。
func BuildQueryFor(assetType, asset string) string {
	a := strings.TrimSpace(asset)
	a = strings.Trim(a, `"`)
	if assetType == "ip" || assetType == "cidr" {
		return fmt.Sprintf("ip=%q", a)
	}
	return BuildQuery(a)
}

func qbase64(query string) string {
	return base64.StdEncoding.EncodeToString([]byte(query))
}

// ---------- crawler.Client 实现 ----------

func (c *Client) Name() string { return "fofa" }

// Fields 统一提取用字段（对标 quake 版 11 项；FOFA 无"备案主体"，unit 恒空）。
const Fields = "link,host,ip,port,protocol,status_code,title,icp,country_name,region"

func (c *Client) Count(token, domain string, start, end string, assetType ...string) (crawler.CountResult, error) {
	var out crawler.CountResult
	params := url.Values{
		"key":     {token},
		"qbase64": {qbase64(BuildQuery(domain))},
		"size":    {"1"},
		"fields":  {"host,ip,port"},
	}
	if c.Full {
		params.Set("full", "true")
	}
	ar, err := c.get(c.search, params)
	if err != nil {
		return out, err
	}
	out.Total = ar.Size
	return out, nil
}

// ScrollFirst 深度查询首页（FOFA 连续翻页接口）。
func (c *Client) ScrollFirst(token, domain string, size int, start, end string, limit int, assetType ...string) (crawler.PageResult, error) {
	return c.scrollPage(token, domain, size, limit, "", assetType...)
}

// ScrollNext 携带 next 游标取下一页。
func (c *Client) ScrollNext(token string, domain string, size int, start, end string, limit int, nextToken string, assetType ...string) (crawler.PageResult, error) {
	if nextToken == "" {
		return crawler.PageResult{}, nil // 无游标即末页
	}
	return c.scrollPage(token, domain, size, limit, nextToken, assetType...)
}

func (c *Client) scrollPage(token, domain string, size, limit int, next string, assetType ...string) (crawler.PageResult, error) {
	var out crawler.PageResult
	at := "domain"
	if len(assetType) > 0 && assetType[0] != "" {
		at = assetType[0]
	}
	params := url.Values{
		"key":     {token},
		"qbase64": {qbase64(BuildQueryFor(at, domain))},
		"fields":  {Fields},
		"size":    {strconv.Itoa(clampSize(size, limit))},
	}
	if c.Full {
		params.Set("full", "true")
	}
	if next != "" {
		params.Set("next", next)
	}
	ar, err := c.get(c.next, params)
	if err != nil {
		return out, err
	}
	var rows [][]json.RawMessage
	if len(ar.Results) > 0 {
		if err := json.Unmarshal(ar.Results, &rows); err != nil {
			return out, fmt.Errorf("results 解析失败: %w", err)
		}
	}
	names := strings.Split(Fields, ",")
	for _, row := range rows {
		rec := map[string]any{}
		for i, n := range names {
			if i < len(row) {
				var v any
				if json.Unmarshal(row[i], &v) == nil {
					rec[n] = v
				}
			}
		}
		out.Records = append(out.Records, extractRecord(domain, rec))
		out.Raw = append(out.Raw, json.RawMessage(row2Raw(rec, names)))
	}
	out.NextToken = ar.Next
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

// row2Raw 把已解码的行按 fields 顺序重新序列化为原始数组形态（归档用）。
func row2Raw(rec map[string]any, names []string) string {
	arr := make([]any, 0, len(names))
	for _, n := range names {
		arr = append(arr, rec[n])
	}
	b, _ := json.Marshal(arr)
	return string(b)
}

// extractRecord 把 FOFA 字段映射为 store.QueryResult 统一字段（对齐 quake FIELD_PATHS 提取结果）。
func extractRecord(domain string, rec map[string]any) store.QueryResult {
	s := func(v any) *string {
		if str, ok := v.(string); ok && str != "" {
			return &str
		}
		return nil
	}
	i64 := func(v any) *int64 {
		switch t := v.(type) {
		case float64:
			return &[]int64{int64(t)}[0]
		case string:
			if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
				return &n
			}
		}
		return nil
	}
	// host 规范化：FOFA 的 host 列可能返回完整 URL（如 https://x:8088，占库内 56%），
	// 此时解析出纯主机名保证 host 语义；端口已有独立列，原始完整地址由 url 字段承载，归档可回溯。
	host := s(rec["host"])
	if host != nil && strings.Contains(*host, "://") {
		if u, perr := url.Parse(*host); perr == nil && u.Hostname() != "" {
			hn := u.Hostname()
			host = &hn
		}
	}
	r := store.QueryResult{
		URL:         s(rec["link"]),
		Host:        host,
		IP:          s(rec["ip"]),
		Port:        i64(rec["port"]),
		ServiceName: s(rec["protocol"]),
		StatusCode:  i64(rec["status_code"]),
		Title:       s(rec["title"]),
		Licence:     s(rec["icp"]),
		// FOFA 标准字段无备案主体：unit 恒空
		CountryCN:  s(rec["country_name"]),
		ProvinceCN: s(rec["region"]),
	}
	// link 多值（list）拆分入口留给调用方（与 quake url 多值拆行同语义）
	return r
}

// UserInfo 余额/配额（免查询次数）。
func (c *Client) UserInfo(token string) (crawler.CreditInfo, error) {
	var out crawler.CreditInfo
	ar, err := c.get(c.info, url.Values{"key": {token}})
	if err != nil {
		return out, err
	}
	out = crawler.CreditInfo{
		Primary:   ar.FofaPoint,
		Secondary: ar.RemainFreePoint,
		QuotaText: fmt.Sprintf("月度剩余查询 %d 次 / 返回 %d 条", ar.RemainAPIQuery, ar.RemainAPIData),
		Baned:     false,
		Username:  ar.Username,
		BanStatus: vipText(ar.IsVip, ar.VipLevel),
	}
	return out, nil
}

func vipText(isVip bool, level int64) string {
	if isVip {
		return fmt.Sprintf("VIP%d", level)
	}
	return "普通用户"
}
