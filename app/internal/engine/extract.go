package engine

import (
	"kongtan/internal/store"

	"fmt"
	"strconv"
	"strings"
)

// 字段提取：11 个关注项，路径与 quake_fetch_demo.py::FIELD_PATHS 一致。
// url 优先级 url → service.http.url → service.http.http_load_url（list 多值拆分，一条一行）；
// 三者皆缺时按 service.name 兜底拼装。

func deepGet(rec map[string]any, path string) any {
	var node any = rec
	for _, key := range strings.Split(path, ".") {
		m, ok := node.(map[string]any)
		if !ok {
			return nil
		}
		node = m[key]
		if node == nil {
			return nil
		}
	}
	return node
}

func firstOf(rec map[string]any, paths ...string) any {
	for _, p := range paths {
		if v := deepGet(rec, p); v != nil {
			return v
		}
	}
	return nil
}

func asStr(v any) (string, bool) {
	s, ok := v.(string)
	if ok && s != "" {
		return s, true
	}
	return "", false
}

func asInt64(v any) (int64, bool) {
	switch t := v.(type) {
	case float64:
		return int64(t), true
	case int64:
		return t, true
	case int:
		return int64(t), true
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func asList(v any) []any {
	l, ok := v.([]any)
	if ok {
		return l
	}
	return nil
}

// Extracted 单条记录提取结果；URLs 为拆分后的多值（一条一行入库）。
type Extracted struct {
	URLs        []string // 拆分后的 url 列表（可能多条或 0 条）
	Host        *string
	IP          *string
	Port        *int64
	ServiceName *string
	StatusCode  *int64
	Title       *string
	Licence     *string
	Unit        *string
	CountryCN   *string
	ProvinceCN  *string
}

func strPtr(v any) *string {
	if s, ok := asStr(v); ok {
		return &s
	}
	return nil
}

func int64Ptr(v any) *int64 {
	if n, ok := asInt64(v); ok {
		return &n
	}
	return nil
}

// Extract 按参考 demo 的路径与优先级提取字段。
func Extract(rec map[string]any) Extracted {
	e := Extracted{
		Host:        strPtr(firstOf(rec, "service.http.host")),
		IP:          strPtr(firstOf(rec, "ip")),
		Port:        int64Ptr(firstOf(rec, "port")),
		ServiceName: strPtr(firstOf(rec, "service.name")),
		StatusCode:  int64Ptr(firstOf(rec, "service.http.status_code")),
		Title:       strPtr(firstOf(rec, "service.http.title")),
		Licence:     strPtr(firstOf(rec, "service.http.icp.licence")),
		Unit:        strPtr(firstOf(rec, "service.http.icp.main_licence.unit")),
		CountryCN:   strPtr(firstOf(rec, "location.country_cn")),
		ProvinceCN:  strPtr(firstOf(rec, "location.province_cn")),
	}
	e.URLs = extractURLs(rec)
	return e
}

// extractURLs url 优先级：url → service.http.url → service.http.http_load_url（list 多值拆分）。
func extractURLs(rec map[string]any) []string {
	var out []string
	loads := deepGet(rec, "service.http.http_load_url")
	if ls := asList(loads); len(ls) > 0 {
		for _, v := range ls {
			if s, ok := asStr(v); ok {
				out = append(out, s)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if s, ok := asStr(deepGet(rec, "url")); ok {
		return []string{s}
	}
	if s, ok := asStr(deepGet(rec, "service.http.url")); ok {
		return []string{s}
	}
	return nil // 不在此兜底拼装；由 assembleURL 处理
}

// assembleURL url 全缺时的兜底拼装（对齐 demo _assemble_url）：
// scheme 由 service.name 决定（http/ssl、https→https；http→http；其他原样；缺失→unknown），
// 拼 ://host[:port]，host 回退 service.http.host → domain → hostname → ip；
// 尾部统一带 /，对齐 Quake 原生 url 的天然形态。
func assembleURL(rec map[string]any) string {
	name := ""
	if v := deepGet(rec, "service.name"); v != nil {
		name, _ = v.(string)
	}
	host := ""
	if v, ok := asStr(deepGet(rec, "service.http.host")); ok {
		host = v
	} else if v, ok := asStr(deepGet(rec, "domain")); ok {
		host = v
	} else if v, ok := asStr(deepGet(rec, "hostname")); ok {
		host = v
	} else if v, ok := asStr(deepGet(rec, "ip")); ok {
		host = v
	}
	if host == "" {
		return ""
	}
	var scheme string
	switch name {
	case "http/ssl", "https":
		scheme = "https"
	case "http":
		scheme = "http"
	case "":
		scheme = "unknown"
	default:
		scheme = name
	}
	url := scheme + "://" + host
	if p, ok := asInt64(deepGet(rec, "port")); ok && p > 0 {
		url += fmt.Sprintf(":%d", p)
	}
	// 对齐 Quake 原生 url 形态（天然以 / 结尾）：拼装结果统一补 /
	url += "/"
	return url
}

// ExtractRecords quake 原始记录 → 统一字段明细列表（url 多值拆行，一条一行）。
// 由 QuakeAdapter 注入使用，实现 crawler.PageResult 的统一字段语义。
func ExtractRecords(rec map[string]any) []store.QueryResult {
	e := Extract(rec)
	urls := e.URLs
	if len(urls) == 0 {
		if u := assembleURL(rec); u != "" {
			urls = []string{u}
		}
	}
	if len(urls) == 0 {
		urls = []string{""} // url 允许 NULL，保持一行占位（明细不丢）
	}
	out := make([]store.QueryResult, 0, len(urls))
	for _, u := range urls {
		out = append(out, store.QueryResult{
			URL: strPtrOf(u), Host: e.Host, IP: e.IP, Port: e.Port,
			ServiceName: e.ServiceName, StatusCode: e.StatusCode, Title: e.Title,
			Licence: e.Licence, Unit: e.Unit, CountryCN: e.CountryCN, ProvinceCN: e.ProvinceCN,
		})
	}
	return out
}

func strPtrOf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
