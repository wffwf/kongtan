# FOFA API 连续翻页接口

> 来源：https://fofa.info/api/batches_pages （抓取时间：2026-12-19）

当针对同一搜索语句进行大规模数据获取时，为了避免使用页码翻页导致数据错位的问题，推出连续翻页接口，可以持续获取所有数据，支持失败重试，无需担心数据错位。

**接口地址**：`/api/v1/search/next`

## 请求参数

| 序号 | 参数 | 必填 | 类型 | 描述 | 示例 |
| --- | --- | --- | --- | --- | --- |
| 1 | qbase64 | 是 | string | 经过 base64 编码后的查询语法，即输入的查询内容 | `aXA9IjEwMy4zNS4xNjguMzgi` |
| 2 | fields | 否 | string | 可选字段，默认 host,ip,port，详见附录 1 | `host,ip,port` |
| 3 | size | 否 | int | 每页查询数量，默认为 100 条，最大支持 10,000 条/页 | `100` |
| 4 | next | 否 | string | 翻页 id，每次响应结果中会返回此值，不传 next id 时默认返回第一页数据 | `1XJLECoGx9cwEyfr6OmF+4dJwBxaVP5rE=` |
| 5 | full | 否 | boolean | 默认搜索一年内的数据，指定为 true 即可搜索全部数据 | `false` |
| 6 | r_type | 否 | string | 可以指定返回 json 格式的数据 | `json` |

## 附录 1：查询接口支持的字段

与查询接口（`/api/v1/search/all`）支持的字段一致，按照示例配置 `fields=ip,host,port` 即可。完整字段清单见《FOFA_API_查询接口.md》附录 1。

| 字段名 | 描述 | 权限 |
| --- | --- | --- |
| ip | ip 地址 | 无 |
| port | 端口 | 无 |
| protocol | 协议名 | 无 |
| country | 国家代码 | 无 |
| country_name | 国家名 | 无 |
| region | 区域 | 无 |
| city | 城市 | 无 |
| longitude | 地理位置 经度 | 无 |
| latitude | 地理位置 纬度 | 无 |
| asn | asn 编号 | 无 |
| org | asn 组织 | 无 |
| host | 主机名 | 无 |
| domain | 域名 | 无 |
| os | 操作系统 | 无 |
| server | 网站 server | 无 |
| icp | icp 备案号 | 无 |
| title | 网站标题 | 无 |
| jarm | jarm 指纹 | 无 |
| header *1 | 网站 header | 无 |
| banner *1 | 协议 banner | 无 |
| cert *1 | 证书 | 无 |
| base_protocol | 基础协议，比如 tcp/udp | 无 |
| link | 资产的 URL 链接 | 无 |
| cert.issuer.org | 证书颁发者组织 | 无 |
| cert.issuer.cn | 证书颁发者通用名称 | 无 |
| cert.subject.org | 证书持有者组织 | 无 |
| cert.subject.cn | 证书持有者通用名称 | 无 |
| tls.ja3s | ja3s 指纹信息 | 无 |
| tls.version | tls 协议版本 | 无 |
| cert.sn | 证书的序列号 | 无 |
| cert.not_before | 证书生效时间 | 无 |
| cert.not_after | 证书到期时间 | 无 |
| cert.domain | 证书中的根域名 | 无 |
| status_code | HTTP 状态码 | 无 |
| header_hash | http/https 相应信息计算的 hash 值 | 个人版及以上 |
| banner_hash | 协议相应信息的完整 hash 值 | 个人版及以上 |
| banner_fid | 协议相应信息架构的指纹值 | 个人版及以上 |
| cname | 域名 cname | 专业版及以上 |
| lastupdatetime | FOFA 最后更新时间 | 专业版及以上 |
| product | 产品名 | 专业版及以上 |
| product_category | 产品分类 | 专业版及以上 |
| product.version | 产品版本号 | 商业版及以上 |
| icon_hash | 返回的 icon_hash 值 | 商业版及以上 |
| cert.is_valid | 证书是否有效 | 商业版及以上 |
| cname_domain | cname 的域名 | 商业版及以上 |
| body | 网站正文内容 | 商业版及以上 |
| cert.is_match | 证书颁发者和持有者是否相同 | 商业版及以上 |
| cert.is_equal | 证书和域名是否匹配 | 商业版及以上 |
| icon | icon 图标 | 企业会员 |
| fidv2 | fidv2 | 企业会员 |
| structinfo | 结构化信息（部分协议支持、比如 elastic、mongodb） | 企业会员 |

> \*1：当查询包含 cert、banner，size 参数值最大为 2000
> \*2：当查询包含 body，size 参数值最大为 500

## 请求示例

FOFA API 支持 cURL、Python、Java、Go 语言的请求，以 cURL 为例：

```bash
curl -X GET "https://fofa.info/api/v1/search/next?qbase64=dGl0bGU9IueZvuW6piI%3D&size=10&key=your-key&next=id"
```

## 响应示例

```json
{
  "error": false, // 是否出现错误
  "size": 163681, // 查询总数量
  "page": 1, // 当前页码
  "consumed_fpoint": 0, // 实扣F点
  "required_fpoints": 0, // 应付F点
  "mode": "extended",
  "next": "yzWlGs8GPJwdxnrDg3h4otdpNZMYF3un4FRjJnGbnkxdsV/rVXrvBw==", // 下一次查询的id，翻页需要带上
  "query": "title=\"百度\"", // 查询语句
  "results": [
    ["737.syyycp.net", "172.67.148.70", "80"],
    ["https://8754570.huicigen.com", "172.67.208.21", "443"],
    ["https://41.syyycp.net", "104.21.29.12", "443"],
    ["9677757.syyycp.net", "104.21.29.12", "80"],
    ["https://512lbbbv.qimiduo.com", "104.21.50.195", "443"],
    ["https://583217806.huifengqing.com", "104.21.40.29", "443"],
    ["https://447ziput.qimiduo.com", "104.21.50.195", "443"],
    ["https://971061.yhitzz.com", "104.21.72.192", "443"],
    ["https://58450830.qimiduo.com", "104.21.50.195", "443"],
    ["https://53551.yhitzz.com", "104.21.72.192", "443"]
  ]
}
```
