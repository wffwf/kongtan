// Package api JSON 信封与公共响应工具（框架 §6.4：{ok, data, error}，空列表回 []）。
package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"kongtan/internal/store"
)

type envelope struct {
	OK    bool   `json:"ok"`
	Data  any    `json:"data,omitempty"`
	Error string `json:"error,omitempty"`
}

func OK(w http.ResponseWriter, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if data == nil {
		data = struct{}{}
	}
	json.NewEncoder(w).Encode(envelope{OK: true, Data: data})
}

func Fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(envelope{OK: false, Error: msg})
}

// ErrStatus 把 store 错误映射为 HTTP 状态码。
func ErrStatus(err error) (int, string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound, "记录不存在"
	case errors.Is(err, store.ErrConflict):
		return http.StatusConflict, "约束冲突（如组内仍有域名）"
	default:
		return http.StatusInternalServerError, err.Error()
	}
}

// PageParams 解析 limit/offset（默认 limit=50, 上限 1000）。
func PageParams(r *http.Request) store.Page {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	if limit > 1000 {
		limit = 1000
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	if offset < 0 {
		offset = 0
	}
	return store.Page{Limit: limit, Offset: offset}
}

// Int64Ptr 解析可选整数指针；不存在返回 nil。
func Int64Ptr(q map[string][]string, key string) *int64 {
	if v, ok := q[key]; ok && v[0] != "" {
		n, err := strconv.ParseInt(v[0], 10, 64)
		if err == nil {
			return &n
		}
	}
	return nil
}

// IntPtr 同上（int）。
func IntPtr(q map[string][]string, key string) *int {
	if v, ok := q[key]; ok && v[0] != "" {
		n, err := strconv.Atoi(v[0])
		if err == nil {
			return &n
		}
	}
	return nil
}

// StrPtr 解析可选字符串指针。
func StrPtr(q map[string][]string, key string) *string {
	if v, ok := q[key]; ok {
		s := v[0]
		return &s
	}
	return nil
}
