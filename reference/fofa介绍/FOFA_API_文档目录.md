# FOFA API 文档目录

> 来源：https://fofa.info/api （左侧导航，抓取时间：2026-12-19）

| 章节 | 页面地址 | 本地文档 |
| --- | --- | --- |
| API 简介 | https://fofa.info/api/introd | FOFA_API_简介.md |
| 使用限制 | https://fofa.info/api/limit | FOFA_API_使用限制.md |
| 请求结构 | https://fofa.info/api/structure | FOFA_API_请求结构.md |
| 查询接口 | https://fofa.info/api | FOFA_API_查询接口.md |
| 聚合接口统计 - 统计聚合 | https://fofa.info/api/stats/statistical | FOFA_API_统计聚合.md |
| 聚合接口统计 - Host 聚合 | https://fofa.info/api/stats/host | FOFA_API_Host聚合.md |
| 基础接口 - 账号信息 | https://fofa.info/api/info | FOFA_API_账号信息.md |
| 专用接口 - 连续翻页接口 | https://fofa.info/api/batches_pages | FOFA_API_连续翻页接口.md |

## 各接口速览

| 接口 | 地址 | 说明 |
| --- | --- | --- |
| 查询接口 | `/api/v1/search/all` | 搜索主机、获取详细信息 |
| 统计聚合 | `/api/v1/search/stats` | 按查询内容生成全球统计信息（前 5 排名），并发限制 5 秒/次 |
| Host 聚合 | `/api/v1/host/{host}` | 生成 host（通常是 ip）聚合信息，并发限制 1 秒/次 |
| 账号信息 | `/api/v1/info/my` | 查看账号状态、email、用户名、余额、会员等级 |
| 连续翻页 | `/api/v1/search/next` | 大规模数据获取，用 next id 翻页，避免数据错位 |
