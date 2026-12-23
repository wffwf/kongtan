# FOFA API 账号信息

> 来源：https://fofa.info/api/info （抓取时间：2026-12-19）

可以查看当前账号的状态、email、用户名、余额、会员等级等基础信息。注：没有查询数据。

**接口地址**：`/api/v1/info/my`

## 请求参数

| 序号 | 参数 | 必填 | 类型 | 描述 |
| --- | --- | --- | --- | --- |
| 1 | key | 是 | string | 个人中心的 key，API 请求的身份标识 |

## 请求示例

FOFA API 支持 cURL、Python、Java、Go 的请求，以 cURL 为例：

```bash
curl -X GET "https://fofa.info/api/v1/info/my?key=your_key"
```

## 响应示例

```json
{
  "error": false, // 是否出现错误
  "email": "fo****t@baimaohui.net", // 邮箱地址
  "username": "fofabot", // 用户名
  "category": "user", // 用户种类
  "fcoin": 0, // F币
  "fofa_point": 49200, // F点
  "remain_free_point": 0, // 剩余免费F点
  "remain_api_query": 49992, // API月度剩余查询次数
  "remain_api_data": 499398, // API月度剩余返回数量
  "isvip": true, // 是否是会员
  "vip_level": 12, // 会员等级
  "is_verified": false,
  "avatar": "https://nosec.org/missing.jpg",
  "message": "",
  "fofacli_ver": "4.0.3",
  "fofa_server": true
}
```
