// Package mcp MCP 服务器端点：为 AI 客户端提供四个查询工具（JSON 响应）。
// 端点 /mcp，鉴权 Authorization: Bearer <mcp_config.token>。
// 工具输入自动识别 url/host：url 先提取 host；host 精确命中 domains 按精确域名查，否则按模糊片段查。
package mcp

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"kongtan/internal/store"
)

// Server MCP 查询端点。
type Server struct {
	ST *store.Store
}

func New(st *store.Store) *Server { return &Server{ST: st} }

// Handler 返回 /mcp 的 HTTP 处理器（含鉴权与工具分发）。
// 客户端请求：POST /mcp {"tool": "all_query|assets_query|links_query|other_assets_query", "input": "example.com"}
// 响应：{"ok":true,"data":[...]}（JSON 数组）。
func (s *Server) Handler(mcpToken string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 鉴权：Bearer mcp token（常量时间比较）
		raw := r.Header.Get("Authorization")
		const prefix = "Bearer "
		got := strings.TrimPrefix(raw, prefix)
		if !strings.HasPrefix(raw, prefix) || subtle.ConstantTimeCompare([]byte(got), []byte(mcpToken)) != 1 {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "未授权：MCP token 无效"})
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusMethodNotAllowed)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "仅支持 POST"})
			return
		}
		var body struct {
			Tool  string `json:"tool"`
			Input string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Tool == "" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "参数错误：需要 tool（all_query/assets_query/links_query/other_assets_query）与 input"})
			return
		}
		input := strings.TrimSpace(body.Input)
		if input == "" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "input 不能为空"})
			return
		}
		// 输入识别：url 提取 host；host 直接用
		host := input
		if strings.Contains(input, "://") {
			host = hostFromURL(input)
		}
		host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))

		var data []map[string]any
		var merr error
		switch body.Tool {
		case "all_query":
			data, merr = s.ST.MCPAllQuery(host)
		case "assets_query":
			data, merr = s.ST.MCPAssetsQuery(host)
		case "links_query":
			data, merr = s.ST.MCPLinksQuery(host)
		case "other_assets_query":
			data, merr = s.ST.MCPOtherAssetsQuery(host)
		default:
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]any{"ok": false,
				"error": fmt.Sprintf("未知 tool %q（可用：all_query/assets_query/links_query/other_assets_query）", body.Tool)})
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		if merr != nil {
			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": merr.Error()})
			return
		}
		if data == nil {
			data = []map[string]any{}
		}
		json.NewEncoder(w).Encode(map[string]any{"ok": true, "tool": body.Tool, "input": host, "data": data})
	})
}

func hostFromURL(raw string) string {
	u := strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	if i := strings.IndexAny(u, "/?#"); i >= 0 {
		u = u[:i]
	}
	return strings.ToLower(strings.TrimSuffix(u, "/"))
}
