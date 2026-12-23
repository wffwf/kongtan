package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"kongtan/internal/crawler"
	"kongtan/internal/engine"
	"kongtan/internal/fofa"
	"kongtan/internal/handler"
	"kongtan/internal/mcp"
	"kongtan/internal/middleware"
	"kongtan/internal/quake"
	"kongtan/internal/store"
	"kongtan/internal/web"
)

func main() {
	var (
		dbPath = flag.String("db", "domains.db", "SQLite 数据库文件路径")
		addr   = flag.String("addr", "127.0.0.1:8080", "监听地址")
		apiKey = flag.String("apikey", "", "控制台鉴权 Key（空 = 不鉴权）；也可用环境变量 KONGTAN_APIKEY")
		rawDir = flag.String("raw-dir", "", "原始响应归档目录（默认 <db 所在目录>/raw；传 - 显式禁用）")
	)
	flag.Parse()
	if *apiKey == "" {
		*apiKey = os.Getenv("KONGTAN_APIKEY")
	}

	st, err := store.Open(*dbPath)
	if err != nil {
		log.Fatalf("打开数据库失败: %v", err)
	}
	defer st.Close()
	log.Printf("数据库就绪: %s（WAL）", *dbPath)

	// 双平台客户端注册表：quake（适配器注入字段提取）+ fofa（原生统一字段）
	quakeAdapter := &quake.QuakeAdapter{
		Client:  quake.New(),
		Extract: engine.ExtractRecords,
	}
	clients := map[string]crawler.Client{
		"quake": quakeAdapter,
		"fofa":  fofa.New(),
	}
	eng := engine.New(st, clients)
	sched := engine.NewScheduler(st, eng, 30*time.Second)
	sched.Start()
	defer sched.Stop()

	// 原始响应归档目录：默认 db 同目录 raw/；传 - 显式禁用
	if *rawDir == "" {
		*rawDir = filepath.Join(filepath.Dir(*dbPath), "raw")
	}
	if *rawDir == "-" {
		*rawDir = ""
	}
	eng.SetRawDir(*rawDir)
	if *rawDir != "" {
		log.Printf("原始响应归档目录: %s", *rawDir)
	}
	h := handler.New(st, eng, *rawDir)
	mcpSrv := mcp.New(st)
	mcpCfg, _ := st.GetOrCreateMCPConfig()

	mux := http.NewServeMux()
	// 页面与静态资源（匿名加载，页面本身无秘密；敏感数据全走 /api）
	mux.Handle("GET /{$}", web.Handler())
	mux.Handle("GET /assets/app.js", web.Handler())
	mux.Handle("GET /assets/app.css", web.Handler())

	// API（统一 withAuth）
	auth := func(hf http.HandlerFunc) http.Handler {
		return middleware.Auth(*apiKey)(http.HandlerFunc(hf))
	}
	mux.Handle("GET /api/overview", auth(h.Overview))
	mux.Handle("GET /api/groups", auth(h.ListGroups))
	mux.Handle("POST /api/groups", auth(h.CreateGroup))
	mux.Handle("DELETE /api/groups/{id}", auth(h.DeleteGroup))
	mux.Handle("GET /api/domains", auth(h.ListDomains))
	mux.Handle("POST /api/domains", auth(h.AddDomains))
	mux.Handle("GET /api/domains/import-template", auth(h.ImportTemplate))
	mux.Handle("PATCH /api/domains/{id}", auth(h.PatchDomain))
	mux.Handle("POST /api/domains/batch", auth(h.BatchDomains))
	mux.Handle("DELETE /api/domains/{id}", auth(h.DeleteDomain))
	mux.Handle("GET /api/domains/export", auth(h.ExportDomains))
	mux.Handle("GET /api/results", auth(h.ListResults))
	mux.Handle("GET /api/assets", auth(h.ListAssets))
	mux.Handle("GET /api/links", auth(h.ListLinks))
	mux.Handle("GET /api/other-assets", auth(h.ListOtherAssets))
	mux.Handle("POST /api/other-assets", auth(h.AddOtherAssets))
	mux.Handle("DELETE /api/other-assets/{id}", auth(h.DeleteOtherAsset))
	mux.Handle("POST /api/other-assets/batch-delete", auth(h.BatchDeleteOtherAssets))
	mux.Handle("GET /api/other-assets/export", auth(h.ExportOtherAssets))
	mux.Handle("GET /api/links/export", auth(h.ExportLinks))
	mux.Handle("POST /api/links/batch-delete", auth(h.BatchDeleteLinks))
	mux.Handle("GET /api/assets/export", auth(h.ExportAssets))
	mux.Handle("GET /api/results/export", auth(h.ExportResults))
	mux.Handle("GET /api/history", auth(h.ListHistory))
	mux.Handle("GET /api/history/export", auth(h.ExportHistory))
	mux.Handle("GET /api/history/{id}/raw", auth(h.DownloadHistoryRaw))
	mux.Handle("GET /api/tasks", auth(h.ListTasks))
	mux.Handle("POST /api/tasks", auth(h.CreateTask))
	mux.Handle("DELETE /api/tasks/{id}", auth(h.DeleteTask))
	mux.Handle("POST /api/tasks/{id}/run", auth(h.RunTask))
	mux.Handle("GET /api/schedules", auth(h.ListSchedules))
	mux.Handle("POST /api/schedules", auth(h.CreateSchedule))
	mux.Handle("PATCH /api/schedules/{id}", auth(h.PatchSchedule))
	mux.Handle("DELETE /api/schedules/{id}", auth(h.DeleteSchedule))
	mux.Handle("GET /api/keys", auth(h.ListKeys))
	mux.Handle("POST /api/keys", auth(h.CreateKey))
	mux.Handle("PATCH /api/keys/{id}", auth(h.PatchKey))
	mux.Handle("DELETE /api/keys/{id}", auth(h.DeleteKey))
	mux.Handle("POST /api/keys/{id}/reset-used", auth(h.ResetUsedCredit))
	mux.Handle("GET /api/keys/credit", auth(h.KeyCreditAll))
	mux.Handle("GET /api/keys/{id}/credit", auth(h.KeyCreditOne))
	mux.Handle("GET /api/blacklist", auth(h.ListBlacklist))
	mux.Handle("POST /api/blacklist", auth(h.AddBlacklist))
	mux.Handle("DELETE /api/blacklist/{id}", auth(h.DeleteBlacklist))
	mux.Handle("GET /api/blacklist/export", auth(h.ExportBlacklist))
	mux.Handle("POST /api/blacklist/batch", auth(h.BatchBlacklist))
	mux.Handle("POST /api/blacklist/clear", auth(h.ClearBlacklist))
	mux.Handle("POST /mcp", mcpSrv.Handler(mcpCfg.Token)) // MCP 端点（独立 token 鉴权）
	mux.Handle("GET /api/policy", auth(h.GetPolicy))
	mux.Handle("GET /api/mcp/config", auth(h.GetMCPConfig))
	mux.Handle("POST /api/mcp/token/reset", auth(h.ResetMCPToken))
	mux.Handle("PATCH /api/policy/{id}", auth(h.PatchPolicy))

	// 中间件链：安全头 → recover → 请求日志
	chain := middleware.Chain(middleware.SecurityHeaders(), middleware.Recover(), middleware.RequestLog())

	if *apiKey == "" {
		log.Printf("警告：未设置 api_key，控制台不鉴权（仅限本机使用）")
	}
	log.Printf("服务启动: http://%s", *addr)
	srv := &http.Server{
		Addr:              *addr,
		Handler:           chain(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Fatal(srv.ListenAndServe())
}
