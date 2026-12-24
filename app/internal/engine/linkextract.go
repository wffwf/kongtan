package engine

import (
	"encoding/json"
	"log"
	"strings"

	"kongtan/internal/store"
)

// linkResources 解析入库：从 Quake 原始记录提取 service.http.link 资源与路径字段，
// 移植 reference/link_resources_import.py 的口径（DATABASE.md §2.10 定稿）：
// 无 md5；is_inner 为本地归属判定（Quake 平台值已弃用——其口径是"引用关系"而非资产归属）；
// first/last_seen 取所在记录的 Quake time；UPSERT 冲突仅刷新 last_seen；FOFA 无此结构跳过。

// LinkHit 单条资源线索。
type LinkHit struct {
	SourceURL *string
	Category  string
	URL       string
	IsInner   *int
	SeenTime  string // 所在记录的 Quake time（ISO UTC）
}

func deepGetStr(rec map[string]any, path string) string {
	if v := deepGet(rec, path); v != nil {
		if s, ok := v.(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// extractLinkHits 从一条 Quake 记录提取资源线索。
func extractLinkHits(rec map[string]any) []LinkHit {
	var out []LinkHit
	seen := map[string]bool{}
	push := func(cat, u string) {
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		out = append(out, LinkHit{Category: cat, URL: u}) // is_inner 由归属判定统一计算
	}

	var walk func(node map[string]any, cat string)
	walk = func(node map[string]any, cat string) {
		if u, ok := node["url"].(string); ok && u != "" {
			push(cat, u)
		}
		for k, v := range node {
			if k == "url" {
				continue
			}
			switch t := v.(type) {
			case map[string]any:
				walk(t, k)
			case []any:
				for _, it := range t {
					if m, ok := it.(map[string]any); ok {
						walk(m, cat)
					} else if s, ok := it.(string); ok && s != "" {
						push(cat, s)
					}
				}
			}
		}
	}
	if link, ok := deepGet(rec, "service.http.link").(map[string]any); ok {
		walk(link, "other")
	}

	// 路径类字段：http_path / url_load（天然站内）
	for field, cat := range map[string]string{
		"service.http.http_path": "http_path",
		"service.http.url_load":  "url_load",
	} {
		switch v := deepGet(rec, field).(type) {
		case string:
			if v != "" && !seen[v] {
				seen[v] = true
				one := 1
				out = append(out, LinkHit{Category: cat, URL: v, IsInner: &one})
			}
		case []any:
			for _, it := range v {
				if s, ok := it.(string); ok && s != "" && !seen[s] {
					seen[s] = true
					one := 1
					out = append(out, LinkHit{Category: cat, URL: s, IsInner: &one})
				}
			}
		}
	}
	return out
}

// judgeInner is_inner 本地归属判定：资源 host 落在所属域名（domains.domain）的域树内
// （相等或以其为后缀）→ 站内(1)；否则站外(0)。Quake 平台的 is_inner 已弃用——
// 其口径是"引用关系"而非资产归属（实测 beian.miit.gov.cn、image.suxiaoban.com 等被误判）。
func judgeInner(resourceHost, ownerDomain string) int {
	rh := strings.ToLower(strings.TrimSpace(resourceHost))
	od := strings.ToLower(strings.TrimSpace(ownerDomain))
	if rh == "" || od == "" {
		return 0
	}
	if rh == od || strings.HasSuffix(rh, "."+od) {
		return 1
	}
	return 0
}

func regSuffix(host string) string {
	parts := strings.Split(host, ".")
	if len(parts) >= 2 {
		return "." + strings.Join(parts[len(parts)-2:], ".")
	}
	return "." + host
}

// parseQuakeTime 归一化 Quake time（2026-09-23T14:21:37.016Z → 2026-09-23T14:21:37Z；无效取本地 UTC）。
func parseQuakeTime(raw string) string {
	if raw != "" && len(raw) >= 19 && strings.HasSuffix(raw, "Z") {
		return raw[:19] + "Z"
	}
	return store.Now()
}

// upsertLinkResources 把一轮解析出的资源线索入库（UPSERT，冲突刷新 last_seen 取更晚 time）。
func (e *Engine) upsertLinkResources(domainID, historyID int64, ownerDomain string, recs []json.RawMessage) {
	if len(recs) == 0 {
		return
	}
	for _, raw := range recs {
		var rec map[string]any
		if json.Unmarshal(raw, &rec) != nil {
			continue
		}
		hits := extractLinkHits(rec)
		if len(hits) == 0 {
			continue
		}
		sourceURL := deepGetStr(rec, "service.http.url")
		if sourceURL == "" {
			sourceURL = deepGetStr(rec, "url")
		}
		if sourceURL == "" {
			sourceURL = deepGetStr(rec, "service.http.host")
		}
		seenAt := parseQuakeTime(deepGetStr(rec, "time"))
		for _, h := range hits {
			// is_inner：本地归属判定（Quake 平台值弃用）；路径类 LinkHit 自带站内标记
			iv := judgeInner(mcpHostFromURL(h.URL), ownerDomain)
			if h.IsInner != nil && *h.IsInner == 1 {
				iv = 1 // 路径类天然站内
			}
			inner := &iv
			if err := e.st.UpsertLinkResource(domainID, historyID, sourceURL, h.Category, h.URL, inner, seenAt); err != nil {
				log.Printf("[links] 入库失败: %v", err)
				return
			}
		}
	}
}

// mcpHostFromURL 从 URL 提取 host（与 store 侧同语义；端口保留）。
func mcpHostFromURL(raw string) string {
	u := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(strings.TrimSuffix(u, "/"))
}

func parseURLHost(raw string) (string, error) {
	// 简单 host 提取（对齐 Python urlparse().hostname 的常用场景）
	u := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(strings.TrimSuffix(u, "/")), nil
}
