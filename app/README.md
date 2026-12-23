# 空探 · 域名资产测绘管理平台

本地部署的域名资产测绘管理平台：维护域名（分组/优先级/黑名单），通过 360 Quake API 按策略周期性（或手动）查询每个域名的暴露资产，每轮明细完整落库；单二进制 Go 服务 + 零依赖原生 JS 控制台。

## 构建与运行

纯 Go 实现（SQLite 用 modernc.org/sqlite 驱动，免 CGO），支持任意平台交叉编译。

```bash
cd app

# Linux
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o kongtan-server-linux-amd64 ./cmd/server

# Windows
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o kongtan-server-windows-amd64.exe ./cmd/server

# 运行（默认 127.0.0.1:8080，不鉴权）
./kongtan-server-linux-amd64

# 指定数据库 / 监听地址 / 鉴权 Key
./kongtan-server-linux-amd64 -db /data/domains.db -addr 127.0.0.1:8080 -apikey <你的控制台Key>
# 鉴权 Key 也可用环境变量：KONGTAN_APIKEY
```

预编译产物在 `app/dist/`（Linux amd64 / Windows amd64）。首次启动自动建库（9 表 + 索引 + 默认全局策略 page_size=100 / max_pages=500）。浏览器打开 `http://127.0.0.1:8080` 即可使用；启用鉴权后首次请求会弹出凭证录入框（存 localStorage）。

## 使用流程

1. **扫描策略**：设置 `window_days`（留空=全量）、`page_size`、`max_pages`。
2. **API Key**：录入 Quake `X-QuakeToken`（保存时自动校验余额）；可设 `max_credit` 积分上限、`sort_order` 使用顺序；"查余额"免积分。
3. **域名管理**：建组 → 新增/批量导入域名。导入支持两种形态：每行一个纯域名，或 CSV `domain,group,priority` 三列（其余列一律忽略取默认值）；`group` 不存在自动创建、留空用页面默认组；`priority` 填 高/中/低 或 2/1/0，留空默认 中（可在「批量导入 → 下载导入模板」获取带填写说明的模板）；自动规范化（小写、取主机名、IDN 转 punycode），IP 地址直接拒绝。
4. **任务与调度**：建任务（组+策略）→ "立即执行"手动扫一轮，或建周期调度（interval_days>0 自动顺延，0=一次性）。
5. **查询结果 / 查询历史**：只读浏览每轮明细与流水；四视图（域名/结果/历史/黑名单）支持 CSV 导出。

## 核心机制

- **计数预检**：每轮 scroll 前先 `search` 接口（size=1，免大流量）取命中总数——零命中直接跳过（主要省积分路径）；`code!=0`（如 q3007 积分不足）立即换 Key 重试预检。
- **余额预判**（本地计算，不调接口）：user/info 仅在 Key 首次选用 / 回退确认 / 手动查余额三个低频基准点调用；日常预检用 `基准快照 − 本地累计消耗` 估算，不求精确，`q3007` 实际报错兜底。余额不足且 `cost ≤ max_credit` 时跳过该域名留待积分充足；`cost > max_credit`（超大域名）照查并三层提醒（history.remark / Toast / 仪表盘提醒卡）。
- **Key 池回退**：按 `sort_order,id` 顺序使用；报错即回退确认（user/info 判定不可用性），`used_credit += fetched_count` 累加，达 `max_credit` 的 Key 直接跳过。**切换 Key 后必须从数据库重取待查询列表**（避免重复查询/漏域名）。
- **明细不去重**（方案 B）：每轮结果直接插入 `query_results`，同资产多轮多行，`history_id` 溯源；不设去重清单。
- **积分防护三层**：本地 `max_credit` 硬闸（不发请求就拦）→ 余额软预判 → 平台 `q3007` 兜底。

## 安全与运维

- 严格 CSP（零内联脚本）、五项安全头；鉴权仅覆盖 `/api/*`，常量时间比较。
- Quake token 明文存库：请限制 `domains.db` 文件权限（`chmod 600`），勿提交公开仓库；日志不打印完整 token。
- 备份（自动处理 WAL）：`sqlite3 domains.db ".backup 'domains-backup.db'"`；检查：`PRAGMA integrity_check;`、`PRAGMA foreign_key_check;`。
- 活跃写入时勿直接 `cp domains.db`（会丢 `-wal` 数据）。

## 目录结构

```
app/
├── cmd/server/          # 装配 + 路由 + 启动
├── internal/
│   ├── web/             # index.html/app.js/app.css（go:embed）
│   ├── handler/         # HTTP handler（含 CSV 导出）
│   ├── api/             # JSON 信封 {ok,data,error}、分页参数
│   ├── middleware/      # 安全头/recover/日志/Bearer 鉴权
│   ├── engine/          # 扫描引擎 + 调度器（预检/余额预判/Key 回退）
│   ├── quake/           # Quake 客户端（scroll/search/user-info）
│   └── store/           # SQLite 访问层 + 域名规范化/punycode
├── go.mod
└── kongtan-server       # 构建产物（单二进制）
```

设计文档见上级目录：`DATABASE.md`（库设计）、`开发提示词.md`（完整开发规范）、`reference/`（Quake 参考脚本与文档）。
