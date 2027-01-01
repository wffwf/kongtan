# 域名资产管理数据库设计（v2 定稿）

> 本文与代码实现一一对应（`app/internal/store/schema.go` 为权威 DDL）。
> 时间统一 UTC，ISO 8601 文本，如 `2026-12-13T00:20:29Z`。
> 数据库文件 `domains.db`，SQLite，UTF-8，WAL 模式；库结构版本 `PRAGMA user_version`，当前 **v2**。

## 1. 表概览（12 表）

| 表名 | 用途 |
| --- | --- |
| `domain_groups` | 域名组，一个域名必须属于一个组 |
| `domains` | 域名及查询状态（核心表） |
| `api_keys` | 查询平台凭证（多平台：quake / fofa） |
| `blacklist` | 查询黑名单，独立表，不与 `domains` 建外键 |
| `scan_policy` | 扫描策略，控制时间窗时长、单页大小与最大翻页数 |
| `tasks` | 扫描任务，绑定"扫哪一组、用什么策略" |
| `schedules` | 调度任务，到点触发某任务，支持周期 |
| `query_history` | 查询历史（每轮查询流水 + 原始响应归档指针） |
| `query_results` | 查询结果明细（每轮查询，不去重） |
| `link_resources` | 资源线索（从原始 JSON 解析的 link/路径资源，已实现） |
| `other_assets` | 其他资产（人工录入/导入，纯网址） |
| `mcp_config` | MCP 服务器鉴权配置（token，供 AI 客户端接入） |

```mermaid
erDiagram
    domain_groups ||--o{ domains : "group_id"
    domain_groups ||--o{ tasks : "group_id"
    tasks ||--o{ schedules : "task_id"
    scan_policy ||--o{ tasks : "policy_id"
    domains ||--o{ query_history : "domain_id"
    domains ||--o{ query_results : "domain_id"
    query_history ||--o{ query_results : "history_id"
    domains ||--o{ link_resources : "domain_id"
    query_history ||--o{ link_resources : "history_id"
    domain_groups ||--o{ other_assets : "group_id"

    domain_groups {
        INTEGER id PK
        TEXT name UK
        TEXT description
        TEXT created_at
    }

    domains {
        INTEGER id PK
        TEXT domain UK
        INTEGER group_id FK
        TEXT source
        TEXT created_at
        INTEGER is_queried
        INTEGER priority
        TEXT last_query_time
        TEXT last_query_platform
    }

    api_keys {
        INTEGER id PK
        TEXT name
        TEXT token UK
        TEXT platform
        INTEGER sort_order
        INTEGER enabled
        INTEGER max_credit
        INTEGER used_credit
        TEXT created_at
    }

    blacklist {
        INTEGER id PK
        TEXT value UK
        TEXT created_at
    }

    scan_policy {
        INTEGER id PK
        INTEGER window_days
        INTEGER page_size
        INTEGER max_pages
        INTEGER enabled
        TEXT updated_at
    }

    tasks {
        INTEGER id PK
        INTEGER group_id FK
        INTEGER policy_id FK
        TEXT created_at
    }

    schedules {
        INTEGER id PK
        INTEGER task_id FK
        TEXT task_name
        TEXT run_at
        INTEGER interval_days
        INTEGER status
        TEXT remark
        TEXT created_at
        TEXT updated_at
    }

    query_history {
        INTEGER id PK
        INTEGER domain_id FK
        INTEGER task_id FK
        INTEGER schedule_id FK
        TEXT platform
        INTEGER key_id FK
        TEXT window_start
        TEXT window_end
        INTEGER reported_total
        INTEGER fetched_count
        INTEGER new_count
        INTEGER cost
        INTEGER status
        TEXT error
        TEXT started_at
        TEXT finished_at
        TEXT remark
        TEXT raw_path
        INTEGER raw_size
        TEXT raw_sha256
        TEXT created_at
    }

    query_results {
        INTEGER id PK
        INTEGER domain_id FK
        INTEGER history_id FK
        TEXT url
        TEXT host
        TEXT ip
        INTEGER port
        TEXT service_name
        INTEGER status_code
        TEXT title
        TEXT licence
        TEXT unit
        TEXT country_cn
        TEXT province_cn
        TEXT created_at
    }

    link_resources {
        INTEGER id PK
        INTEGER domain_id FK
        INTEGER history_id FK
        TEXT source_url
        TEXT category
        TEXT url
        INTEGER is_inner
        TEXT first_seen
        TEXT last_seen
    }

    other_assets {
        INTEGER id PK
        INTEGER group_id FK
        TEXT url
        TEXT host
        TEXT first_seen
        TEXT last_seen
    }

    mcp_config {
        INTEGER id PK
        TEXT token UK
        TEXT created_at
        TEXT updated_at
    }
```

## 2. 表结构

### 2.1 `domain_groups` 域名组

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 组 id |
| `name` | TEXT | UNIQUE，COLLATE NOCASE，非空 | 组名，忽略大小写 |
| `description` | TEXT | 默认 `''` | 组说明 |
| `created_at` | TEXT | 非空 | 创建时间 |

- 同名重复创建返回已有记录；组内有域名时删除 RESTRICT；删组级联删其任务与调度。
- 展示口径：组的域名数含黑名单域名，另出 `blocked_count`（在黑名单中的数量）；进度分母 = 域名数 − 黑名单数。

### 2.2 `domains` 域名（核心表）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 域名 id |
| `domain` | TEXT | UNIQUE，COLLATE NOCASE，非空 | 资产标识：域名行存域名；ip/cidr 行存 IP/CIDR 字面量（见 asset_type） |
| `asset_type` | TEXT | 非空，默认 `'domain'`，CHECK ∈ {domain, ip, cidr} | 资产类型：决定引擎查询语句（`domain: "x"` / `ip: "x"`）；**仅 IPv4**（`ip` 存 IPv4，`cidr` 存 IPv4 段如 `1.2.3.0/24`），不支持 IPv6 |
| `group_id` | INTEGER | 外键 → `domain_groups.id`，RESTRICT | 所属组 |
| `source` | TEXT | 默认 `'cli'` | 来源标记（Web 导入写 `'web'`） |
| `created_at` | TEXT | 非空 | 入库时间 |
| `is_queried` | INTEGER | 默认 0，CHECK ∈ {0,1} | 是否已查询；重新扫描时整组归 0（见重置规则） |
| `priority` | INTEGER | 默认 1，CHECK ∈ {0,1,2} | 0 低 / 1 中 / 2 高，高最先进入待查询队列 |
| `last_query_time` | TEXT | 可空 | 上次查询时间（重置时保留，展示为"上次查询"） |
| `last_query_platform` | TEXT | 可空 | 上次查询平台 |

- **表级约束说明**：早期版本曾有表级 CHECK（`is_queried=0 OR last_query_time/platform 非空`），因与"重新扫描整组"功能冲突已移除——整组重查前把 `is_queried` 批量归 0，归 0 时保留 `last_query_time/platform` 作为上次查询留痕；既有库经 `user_version` 迁移自动取消。
- **重新扫描重置规则**：任务/调度（含立即执行）触发时，先检查组内待查询队列（排除黑名单后）——**队列为空**才执行 `UPDATE domains SET is_queried=0 WHERE group_id=? AND is_queried=1` 整组进入下一轮重查；**队列非空则断点续跑，不重置**。
- 规范化约定：统一小写、去首尾空白与结尾点、只取主机名（支持 URL/端口/userinfo）、IDN 转 punycode（RFC 3492 自实现）；`www.example.com` 与 `example.com` 视为不同域名。
- **双轨校验（方案 F）**：导入按输入形态分流——域名形态走原校验（punycode）标 `asset_type='domain'`；**IPv4/CIDRv4 形态**走 IP 校验标 `'ip'/'cidr'`（不支持 IPv6），`domain` 列存 IP/段字面量。裸 IP 域名输入不再一律拒绝（域名管理展示类型标签）。
- **IP/CIDR 查询语义**：`ip: "221.178.210.24"`（单 IP）与 `ip: "1.2.3.0/24"`（段扫描）；Quake/FOFA 语法均原生支持。CIDR 行视为一个资产（整段一轮查询），不做展开。
- 索引：`(group_id, id)`、`(is_queried, priority DESC, id)`。`id` 用 AUTOINCREMENT，重复导入消耗自增号。

### 2.3 `api_keys` 平台凭证（多平台）

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | Key id |
| `name` | TEXT | 非空 | Key 名称 |
| `token` | TEXT | UNIQUE，非空 | 密钥，明文存储 |
| `platform` | TEXT | 非空 | 所属平台：`quake` / `fofa`（引擎按此分发到对应客户端） |
| `sort_order` | INTEGER | 默认 0 | 越小越靠前 |
| `enabled` | INTEGER | 默认 1，CHECK ∈ {0,1} | 是否启用 |
| `max_credit` | INTEGER | 可空，CHECK ≥ 0（NULL = 不限制） | 最大积分上限：预检阶段 `used_credit + cost > max_credit` 时跳过该域名（留待下个周期）；run 循环不做逐域名重检，允许轻微超限 |
| `used_credit` | INTEGER | 默认 0，CHECK ≥ 0 | 累计已消耗积分（系统自动维护，`+= fetched_count`） |
| `created_at` | TEXT | 非空 | 创建时间 |

- Key 池全局按 `ORDER BY sort_order, id` 顺序使用（不区分平台）；入选条件 `enabled=1 AND (max_credit IS NULL OR used_credit < max_credit)`；达上限直接跳过不发请求。**用哪个 Key 决定该轮查询哪个平台**。
- Key 报错回退时先用对应平台余额接口确认（无效/baned/积分为 0 判"不可用"，临时故障仅本轮跳过），确认结果附在 history。
- 余额展示不入库：Web"查余额"实时透传（Quake `credit+persistent_credit`；FOFA `F点+免费F点`，另显示月度查询/返回配额）。
- 安全：token 明文保存，限制库文件权限，日志不打印完整 token。

### 2.4 `blacklist` 黑名单

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 记录 id |
| `value` | TEXT | UNIQUE，非空 | 黑名单域名，大小写敏感 |
| `created_at` | TEXT | 非空 | 加入时间 |

- 仅完整域名精确匹配；过滤用 `lower(trim(value))` 比较；可含未入库域名。黑名单不阻止入库、不改变 `is_queried`，只把域名挡在待查询队列外；移除后自动回到队列。
- 批量能力：Web 批量解除（事务）、清空、导出 CSV、关键词筛选。

### 2.5 `scan_policy` 扫描策略

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 策略 id |
| `window_days` | INTEGER | 可空 | 回看时长（天）；NULL = 全量（最早→现在）；**FOFA 平台忽略**（见 §7） |
| `page_size` | INTEGER | 默认 100，CHECK ≥ 1 | 单页条数 |
| `max_pages` | INTEGER | 默认 500，CHECK ≥ 1 | 单轮最大翻页数，撞线即停 |
| `enabled` | INTEGER | 默认 1 | 启停 |
| `updated_at` | TEXT | 非空 | 修改时间 |

- 一般单条全局策略；任务可绑独立策略（`tasks.policy_id`）。Quake 时间窗换算：`start = now - window_days`（UTC 空格格式）→ `end = now`，预检与 scroll 共用同一对参数。FOFA 数据范围只有粗粒度（一年内 / full 全部），`window_days` 不参与。

### 2.6 `tasks` 任务 / 2.7 `schedules` 调度

- `tasks`：绑定"扫哪组 + 用哪个策略（可空=全局默认）"；删组级联删任务。
- `schedules`：`run_at`(UTC ISO 8601) + `interval_days`(0=一次性) + `status`(0 待执行/1 执行中/2 已完成/3 失败)。调度器 goroutine 每 30s 轮询 `status=0 AND run_at<=now`；顺延规则——完成且周期>0：`run_at = 上次计划时间 + interval_days`，status 回 0；一次性完成：`run_at` 置 NULL、status=2/3；修改配置：`run_at = 当前时间 + interval_days` 重新起算。
- Web 界面时间统一北京时间展示与控件选择（`datetime-local`，前端自动转换 UTC 存储），库内恒为 UTC。

### 2.8 `query_history` 查询历史

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 历史 id |
| `domain_id` | INTEGER | 外键 → domains，非空 | 查询的域名 |
| `task_id` / `schedule_id` | INTEGER | 外键，可空 | 溯源（均可空，无级联；删任务/调度前系统自动置 NULL，历史保留） |
| `platform` | TEXT | 非空 | 实际使用的平台（quake / fofa） |
| `key_id` | INTEGER | 外键，可空 | 使用的 Key（回退切换按顺序各记一条） |
| `window_start` / `window_end` | TEXT | 可空 | 时间窗（UTC；Quake 有值，FOFA 为空） |
| `reported_total` | INTEGER | 可空 | 预检命中数（Quake `meta.pagination.total` / FOFA `size`） |
| `fetched_count` / `new_count` | INTEGER | 非空 | 实拉条数 = 实插明细条数（方案 B 不去重，两者恒相等） |
| `cost` | INTEGER | 可空 | 消耗；轮末修正为实取条数（预检预估值仅作对账基准） |
| `status` | INTEGER | CHECK ∈ {0,1,2} | 0 成功 / 1 部分完成 / 2 失败（语义见下） |
| `error` | TEXT | 可空 | 失败/中断原因（如 `q3007 积分不足`） |
| `started_at` / `finished_at` | TEXT | 非空/可空 | 起止时间（UTC） |
| `remark` | TEXT | 可空 | 备注（超大域名提醒文案等） |
| `raw_path` | TEXT | 可空 | 原始响应归档相对路径 `raw/{platform}/{域名}/{id}.json.gz` |
| `raw_size` | INTEGER | 可空 | 归档文件字节数 |
| `raw_sha256` | TEXT | 可空 | 归档 gz 文件字节的 SHA-256 |
| `created_at` | TEXT | 非空 | 创建时间 |

**status 判定语义**：
- `0 成功`：以 `data` 为空正常结束（含预检 total=0 跳过）；
- `1 部分完成`：撞 `max_pages` / 达 `limit` / 中途报错但已入库部分数据；**预检命中 N>0 但 scroll 一条未返回（fetched=0）**——矛盾轮次，error 记"预检命中 N 条但 scroll 未返回任何记录（平台数据刷新差异或限速扣减），本轮计 0 拉取，建议重扫"，`is_queried` 保持 0 等重扫；
- `2 失败`：预检/scroll 首轮即报错未入库任何数据；余额不足按 `max_credit` 规则主动跳过（`fetched_count=0`，error 记"积分不足已跳过，留待积分充足"）。

**临时错误重试**：限速（Quake q3005 / FOFA HTTP 429 `[-45012] 请求速度过快` / `[-104]`）、平台 5xx、网络超时按临时错误处理——指数退避 5s→10s→20s→40s→80s（最多 5 次，单次上限 2 分钟），**同一 Key 重试并复用同一轮次流水**（不新开 history）；耗尽后记 `2` 并注明"重试 5 次后仍失败"。确定性错误（积分不足/Key 无效/baned/语法错误）走 Key 回退，不重试。

**原始响应归档**：轮次结束把平台原始记录（未提取的完整 JSON；Quake 为对象数组、FOFA 为按 fields 顺序的数组的数组）gzip 写盘，临时文件+原子改名落盘，`sha256` 为 **gz 文件字节**校验和。默认目录 `<db 所在目录>/raw`（启动参数 `--raw-dir` 可改，传 `-` 禁用）。下载接口 `GET /api/history/{id}/raw`。空 data 轮次同样归档（矛盾轮次排查凭证）。保留策略（每域名最近 N 轮，旧文件删除并清空指针）函数已就位。

### 2.9 `query_results` 查询结果明细

| 顺序 | 字段 | 说明 |
| --- | --- | --- |
| 1-3 | `id` / `domain_id` / `history_id` | 明细归属与轮次溯源 |
| 4 | `url` | 资产 URL（Quake：`url`→`service.http.url`→`service.http.http_load_url` 三级回退 + 按 `service.name` 兜底拼装，**拼装结果尾部统一带 `/`**，对齐 Quake 原生 url 天然形态；FOFA=`link`；多值拆行一条一行） |
| 5-7 | `host` / `ip` / `port` | 主机/IP/端口 |
| 8 | `service_name` | 协议（Quake=`service.name`；FOFA=`protocol`） |
| 9 | `status_code` | HTTP 状态码 |
| 10-12 | `title` / `licence` / `unit` | 标题/备案号/备案主体（**FOFA 标准字段无 unit，恒空**） |
| 13-14 | `country_cn` / `province_cn` | 国家/省份（FOFA=`country_name`/`region`） |
| 15 | `created_at` | 入库时间 |

- **方案 B 不去重**：每轮直插，同资产多轮多行；`history_id` 溯源，历史各轮明细完整回溯。
- 索引：`(domain_id, id)`。

### 2.10 `link_resources` 资源线索（已实现：Quake 查询时顺手解析入库；Python 回填脚本 `reference/link_resources_import.py`）

从原始 JSON（Quake `service.http.link` 的 img/other/iframe/script 结构 + `http_path`/`url_load`）解析出的网址线索，独立入库展示。渗透价值：iframe/script/站外资源暴露隐藏子系统、接口路径与第三方依赖。**FOFA 记录无此结构，跳过**。

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 记录 id |
| `domain_id` | INTEGER | 外键 → domains，非空 | 归属域名 |
| `history_id` | INTEGER | 外键 → query_history，非空 | 首次发现的轮次 |
| `source_url` | TEXT | 可空 | 所在资产的 url（从哪条记录挖出） |
| `category` | TEXT | 非空 | 资源类别：img / other / iframe / script / http_path / url_load |
| `url` | TEXT | 非空 | 资源地址 |
| `is_inner` | INTEGER | 非空 | **本地归属判定**（已落地引擎与存量重算；Quake 平台的 is_inner 已弃用——其口径是"引用关系"而非资产归属，如 beian.miit.gov.cn、image.suxiaoban.com 被平台判站内/站外混乱）：资源 URL 的 host 是否落在所属域名的域树内（相等或以其为后缀）→ 1 站内，否则 0 站外；`data:` 内联资源与路径类（http_path/url_load）判站内；无法解析 host 判站外 |
| `first_seen` | TEXT | 非空 | 首次被观测时间 = 首次解析时**所在记录的 Quake `time`**（平台采集时间，非本地写入时间） |
| `last_seen` | TEXT | 非空 | 最近被观测时间 = 最近解析时所在记录的 Quake `time`（同资源 UPSERT 刷新） |
| UNIQUE | `(domain_id, source_url, category, url)` | | 同资产同类别同 URL 只留一条，UPSERT 刷新 last_seen |

- **解析时机**：轮次归档时顺手解析（`archiveRaw` 处 rawRecords 已在内存，零额外请求）；解析器移植参考脚本 `extract_link_urls` 的 walk 逻辑（兼容 link 为 list/字符串/任意层含 url 键）。
- **存量回填**：提供遍历 `raw_path` 归档文件的回填接口（幂等，UNIQUE 冲突仅刷新 last_seen）；**Python 落地实现**：`reference/link_resources_import.py`（`--db/--raw-dir/--domain/--dry-run`）。
- **展示**：独立视图「资源线索」（`GET /api/links` + CSV 导出；组/类别/站内外含未知/关键词筛选；默认排序站外与 iframe/script 置前）；**注意 md5 不入库**（用户定稿），**FOFA 无此结构不入库**。
- 保留策略联动：归档 gz 清理不影响本表（解析结果已入库，与归档解耦）。

### 2.11 资产视图（URL 归一化去重，虚拟视图非实体表）

`query_results` 按"域名 + 归一化 URL"去重的实时查询视图，每条资产只显示最新一轮的明细。

**归一化口径（定稿）**：`trim(url, '/')` **仅去尾斜杠**；协议（http/https）、大小写、端口、路径全部保持原样参与区分——`http://x` 与 `https://x` 是两条，`:443` 与 `:80` 是两条，`https://X` 与 `https://x` 是两条。

```sql
WITH ranked AS (
  SELECT
    r.domain_id,                          -- PARTITION BY 引用的列必须先选出
    g.name   AS group_name,
    d.domain,
    r.url,
    r.host,
    r.title,
    r.status_code,
    r.licence,
    r.unit,
    r.ip,
    r.port,
    r.service_name,
    r.created_at AS last_seen,
    r.history_id,
    r.id AS result_id,
    trim(r.url, '/') AS url_key           -- 归一化键：仅去尾斜杠
  FROM query_results r
  JOIN domains       d ON d.id = r.domain_id
  JOIN domain_groups g ON g.id = d.group_id
  WHERE r.url IS NOT NULL AND r.url <> ''
    -- AND g.name = ?        -- 可选：按组筛
    -- AND d.domain = ?      -- 可选：按域名筛（精确）
    -- AND d.domain LIKE ?   -- 可选：按域名筛（模糊）
),
dedup AS (
  SELECT *,
    ROW_NUMBER() OVER (
      PARTITION BY domain_id, url_key      -- 按 域名+去尾斜杠URL 去重
      ORDER BY history_id DESC, result_id DESC
    ) AS rn
  FROM ranked
)
SELECT group_name, domain, url, host, title, status_code, licence, unit, ip, port, service_name, last_seen
FROM dedup
WHERE rn = 1
ORDER BY domain, url_key
LIMIT ? OFFSET ?;                          -- 服务端分页
```

- 展示的 `url` 为最新一条的平台原始形态（Quake 原生/拼装带 `/`，FOFA 不带 `/`），去重只在键上做，不篡改原始数据。
- 程序实现：`GET /api/assets`（组/域名筛选 + 关键词 + 服务端分页）与 `GET /api/assets/export`（CSV 导出，同筛选参数、分批流式），Web「资产视图」。
- **实现注意**：去重总数不能用 `COUNT(DISTINCT a, b)`（SQLite 多参数语义不可靠），必须与列表同口径——对 `ROW_NUMBER() OVER (PARTITION BY r.domain_id, trim(r.url,'/'))` 子查询计数（教训：两种口径曾差 201 行）。

### 2.13 `mcp_config` MCP 鉴权配置

MCP（Model Context Protocol）服务器端点的鉴权凭证，供 AI 客户端（Cursor/纳米等）接入查询。

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 配置 id |
| `token` | TEXT | UNIQUE，非空 | MCP Bearer token（系统生成 UUID，Web 可重置） |
| `created_at` / `updated_at` | TEXT | 非空 | 生成/重置时间 |

- 单行配置（首次访问自动生成 token）；端点 `/mcp`，鉴权 `Authorization: Bearer <token>`，常量时间比较。
- Web「MCP」视图展示客户端接入 JSON（url 取当前监听地址）与 token 重置按钮。
- 四个查询工具：`all_query`（明细 URL 去重合并）、`assets_query`（资产视图）、`links_query`（资源线索，仅站内）、`other_assets_query`（其他资产 URL）——输入自动识别 url/host，host 精确命中按精确域名查，否则按模糊片段查。

### 2.12 `other_assets` 其他资产（人工录入）

人工输入/导入的资产，纯网址格式（如 `https://www.yzrc.net/company/c_show-id_2101847448.html`、`http://dicht.luskan.familyds.net:8096/web/index.html`）；**支持 IP 形式**（如 `https://221.178.210.24:8090/path/filename.html`，host 提取为 `221.178.210.24:8090`）。

| 字段 | 类型 | 约束 | 说明 |
| --- | --- | --- | --- |
| `id` | INTEGER | PK 自增 | 记录 id |
| `group_id` | INTEGER | 外键 → domain_groups，非空，删组级联 | 所属组 |
| `url` | TEXT | 非空 | 归一化后的完整网址（scheme/host 小写，无 `://` 时补 `http://`，去尾斜杠；无路径补 `/`） |
| `host` | TEXT | 非空 | 从 URL 提取的主机名（含端口，如 `dicht.luskan.familyds.net:8096`） |
| `first_seen` | TEXT | 非空 | 首次录入时间（系统生成） |
| `last_seen` | TEXT | 非空 | 最近确认时间（重复导入刷新） |
| UNIQUE | `(group_id, url)` | | 同组同 URL 只留一条 |

- 批量导入：非法格式进 `rejected` 明细（不阻塞其他行）；重复导入刷新 `last_seen`。

## 3. 约束汇总

| 约束 | 位置 | 说明 |
| --- | --- | --- |
| 主键 | 12 表 | 均 `INTEGER PRIMARY KEY AUTOINCREMENT` |
| 外键 | `domains.group_id` | 删组 RESTRICT |
| 外键 | `tasks.group_id` / `tasks.policy_id` | 删组级联删任务；policy 可空 |
| 外键 | `schedules.task_id` | 删任务级联删调度 |
| 外键 | `query_results.domain_id` / `query_history.domain_id` / `link_resources.domain_id` | 明细/流水/资源线索 → 域名 |
| 外键 | `other_assets.group_id` | 人工资产 → 组，删组级联 |
| 外键 | `query_history.task_id` / `schedule_id` / `key_id` | 溯源（可空，无级联）；删任务/调度前系统自动置 NULL 保留历史 |
| 唯一 | `domains.domain` / `domain_groups.name` | NOCASE |
| 唯一 | `api_keys.token` / `blacklist.value` | value 区分大小写 |
| 唯一 | `link_resources (domain_id, source_url, category, url)` | 资源线索去重键，UPSERT 刷新 last_seen |
| 唯一 | `other_assets (group_id, url)` | 人工资产去重键，重复导入刷新 last_seen |
| 唯一 | `mcp_config.token` | MCP 鉴权 token，系统生成 |
| 枚举 | `domains.is_queried` / `priority`、`api_keys.enabled`、`schedules.status`、`query_history.status` | 见各表 |
| 迁移 | `PRAGMA user_version` | **v2**：v0→v1 取消 domains 表级 CHECK（重建表）；v1→v2 加 raw 三列；v3：加 `link_resources` 表；v4：加 `other_assets` 表；v5：加 `mcp_config` 表；v6：domains 加 `asset_type` 列（存量置 domain，支持 IP/CIDR 混入，方案 F） |

- SQLite 默认不检查外键，连接串已带 `_pragma=foreign_keys(1)`（modernc.org/sqlite 纯 Go 驱动，免 CGO 支持交叉编译）。

## 4. 数据流转

**入库**：规范化 → 拒 IP → 校验组 → 唯一约束（重复返回已有记录）。批量导入支持纯域名行与 CSV `domain,group,priority` 三列（多余列一律忽略取默认值；`#` 说明行/表头行跳过；priority 高/中/低 或 2/1/0，留空默认中；组不存在自动创建；UTF-8 BOM/CRLF/GBK 编码自动兼容，priority 非法报 400 带行号；模板下载 `GET /api/domains/import-template`）。

**查询回写**：成功（含部分完成且有数据）写 `is_queried=1`+时间+平台；失败/矛盾轮次保持待查询。

**重新扫描**：见 §2.2 重置规则（队列空才整组归 0，非空断点续跑）。

**黑名单**：只挡队列，不影响状态；仪表盘与各组进度显式呈现 `blocked_count` 口径。

## 5. 常用 SQL

```sql
-- 按组统计（进度分母不含黑名单）
SELECT g.id, g.name, COUNT(d.id) AS domain_count,
       COALESCE(SUM(d.is_queried), 0) AS queried_count,
       COALESCE(SUM(CASE WHEN lower(trim(d.domain)) IN (SELECT lower(trim(value)) FROM blacklist)
                         THEN 1 ELSE 0 END), 0) AS blocked_count
FROM domain_groups g LEFT JOIN domains d ON d.group_id = g.id
GROUP BY g.id ORDER BY g.id;

-- 待查询队列（排除黑名单，按优先级）
SELECT d.id, d.domain FROM domains d
WHERE d.is_queried = 0
  AND d.domain NOT IN (SELECT lower(trim(value)) FROM blacklist)
ORDER BY d.priority DESC, d.id;

-- 可用 Key（启用且未达积分上限）
SELECT id, name, platform FROM api_keys
WHERE enabled = 1 AND (max_credit IS NULL OR used_credit < max_credit)
ORDER BY sort_order, id;
```

## 6. 运维

- 备份（自动处理 WAL）：`sqlite3 domains.db ".backup 'domains-backup.db'"`；`PRAGMA integrity_check;`、`PRAGMA foreign_key_check;`、`VACUUM;`
- 运行时存在 `domains.db / -wal / -shm` 三件套属 WAL 正常产物；活跃写入勿直接 `cp` 主文件。
- 原始归档目录 `raw/` 独立于库，可单独备份/清理；gz 压缩率约 85%。
- 跨平台构建：`CGO_ENABLED=0 GOOS=linux|windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" ./cmd/server`（产物见 `app/dist/`）。

## 7. 已知限制

1. 仅域名输入，IPv4/IPv6 拒绝。
2. 黑名单仅精确匹配，不支持通配/后缀。
3. 域名全局唯一，不能属多组。
4. API Key 无轮换历史与过期时间；`used_credit` 为本地累计，手工改库会与平台真实消耗偏差。
5. `platform` 无数据库层枚举，业务约定 `quake`/`fofa`；未知平台的 Key 不参与查询。
6. 不做资产去重/清单汇总表（方案 B；资产视图为实时去重虚拟视图，link_resources 为解析入库的资源线索表）。
7. FOFA 无时间窗参数，`window_days` 不生效；数据范围仅一年内 / full 粗粒度（FOFA `Full` 标志当前默认一年内，未开放 UI）。
