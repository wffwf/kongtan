# FOFA API 统计聚合

> 来源：https://fofa.info/api/stats/statistical （抓取时间：2026-12-19）

根据当前的查询内容，生成全球统计信息，当前可统计每个字段的前 5 排名。该接口限制请求并发为 5 秒/次。

**接口地址**：`/api/v1/search/stats`

## 请求参数

| 序号 | 参数 | 必填 | 类型 | 描述 | 示例 |
| --- | --- | --- | --- | --- | --- |
| 1 | qbase64 | 是 | string | 经过 base64 编码后的查询语法，即输入的查询内容 | `aXA9IjEwMy4zNS4xNjguMzgi` |
| 2 | fields | 否 | string | 要统计的字段，多个以逗号分隔，详见附录 2 | `protocol,domain,port` |

## 附录 2：统计聚合接口支持的字段

按照示例配置 `fields=protocol,domain,port` 即可。

| 字段名 | 描述 | 权限 |
| --- | --- | --- |
| protocol | 协议 | 无 |
| domain | 域名 | 无 |
| port | 端口 | 无 |
| title | http 标题 | 无 |
| os | 操作系统 | 无 |
| server | http server 信息 | 无 |
| country | 国家、城市统计 | 无 |
| asn | asn 编号 | 无 |
| org | asn 组织 | 无 |
| asset_type | 资产类型 | 无 |
| fidv2 | fidv2 统计 | 无 |
| icp | icp 备案信息 | 无 |

## 返回结果字段

| 字段名 | 描述 |
| --- | --- |
| distinct | 唯一计数，支持字段：server, icp, domain, title, fidv2 |
| aggs | 聚合信息 |

## 请求示例

FOFA API 支持 cURL、Python、Java、Go 语言的请求，以 cURL 为例：

```bash
curl -X GET "https://fofa.info/api/v1/search/stats?fields=title&qbase64=dGl0bGU9IueZvuW6piI%3D&key=your_key"
```

## 响应示例

```json
{
  "error": false, // 是否出现错误
  "consumed_fpoint": 0, // 实扣F点
  "required_fpoints": 0, // 应付F点
  "size": 4277422, // 查询总数量
  "distinct": {
    "ip": 32933,
    "title": 82280
  },
  "aggs": {
    "title": [
      { "count": 76234, "name": "网站未备案或已被封禁——百度智能云云主机管家服务" },
      { "count": 50220, "name": "百度一下, 你就知道" },
      { "count": 39532, "name": "百度热榜" },
      { "count": 37177, "name": "百度 H5 - 真正免费的 H5 页面制作平台" },
      { "count": 33986, "name": "百度SEO" }
    ]
  },
  "lastupdatetime": "2022-05-23 15:00:00"
}
```
