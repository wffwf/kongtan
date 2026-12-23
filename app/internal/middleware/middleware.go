package middleware

import (
	"crypto/subtle"
	"log"
	"net/http"
	"strings"
	"time"
)

// Chain 顺序：安全头 → recover → 请求日志（外层先包）。

type Middleware func(http.Handler) http.Handler

// Chain 按序叠加：Chain(a, b, c)(h) = a(b(c(h)))，a 最外层。
func Chain(mws ...Middleware) Middleware {
	return func(h http.Handler) http.Handler {
		for i := len(mws) - 1; i >= 0; i-- {
			h = mws[i](h)
		}
		return h
	}
}

// SecurityHeaders 安全响应头（CSP 等五项，框架 §6.3）。
// 页面零内联脚本 → script-src 'self'；样式独立文件 → style-src 'self'。
func SecurityHeaders() Middleware {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hd := w.Header()
			hd.Set("Content-Security-Policy",
				"default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'")
			hd.Set("X-Content-Type-Options", "nosniff")
			hd.Set("X-Frame-Options", "DENY")
			hd.Set("Referrer-Policy", "no-referrer")
			hd.Set("Cross-Origin-Opener-Policy", "same-origin")
			hd.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.ServeHTTP(w, r)
		})
	}
}

// Recover panic 恢复：单 panic 不拖垮进程，返回 500 JSON。
func Recover() Middleware {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					log.Printf("[recover] %s %s panic: %v", r.Method, r.URL.Path, rec)
					// 头可能已写出，此处尽力响应
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"ok":false,"error":"服务器内部错误"}`))
				}
			}()
			h.ServeHTTP(w, r)
		})
	}
}

// statusWriter 捕获状态码供日志使用。
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (sw *statusWriter) WriteHeader(code int) {
	sw.status = code
	sw.ResponseWriter.WriteHeader(code)
}

// RequestLog method/path/status/耗时/客户端 IP。
func RequestLog() Middleware {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
			h.ServeHTTP(sw, r)
			log.Printf("[http] %s %s -> %d %s (%s) ip=%s",
				r.Method, r.URL.Path, sw.status, http.StatusText(sw.status),
				time.Since(start).Round(time.Millisecond), clientIP(r))
		})
	}
}

func clientIP(r *http.Request) string {
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		return host[:i]
	}
	return host
}

// Auth Bearer api_key 鉴权（仅 /api/*）；api_key 为空 = 放行；常量时间比较。
func Auth(apiKey string) Middleware {
	return func(h http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if apiKey == "" {
				h.ServeHTTP(w, r)
				return
			}
			raw := r.Header.Get("Authorization")
			const prefix = "Bearer "
			got := ""
			if strings.HasPrefix(raw, prefix) {
				got = strings.TrimPrefix(raw, prefix)
			}
			if subtle.ConstantTimeCompare([]byte(got), []byte(apiKey)) != 1 {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"ok":false,"error":"未授权：请在页面录入凭证"}`))
				return
			}
			h.ServeHTTP(w, r)
		})
	}
}
