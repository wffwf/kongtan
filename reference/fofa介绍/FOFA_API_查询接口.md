# FOFA API 查询接口

> 来源：https://fofa.info/api （抓取时间：2026-12-19）

提供搜索主机、获取详细信息的方法，使开发更容易。

**接口地址**：`/api/v1/search/all`

## 请求参数

| 序号 | 参数 | 必填 | 类型 | 描述 | 示例 |
| --- | --- | --- | --- | --- | --- |
| 1 | qbase64 | 是 | string | 经过 base64 编码后的查询语法，即输入的查询内容 | `aXA9IjEwMy4zNS4xNjguMzgi` |
| 2 | fields | 否 | string | 可选字段，默认 host,ip,port，详见附录 1 | `host,ip,port` |
| 3 | page | 否 | int | 是否翻页，默认为第一页，按照更新时间排序 | `1` |
| 4 | size | 否 | int | 每页查询数量，默认为 100 条，最大支持 10,000 条/页 | `100` |
| 5 | full | 否 | boolean | 默认搜索一年内的数据，指定为 true 即可搜索全部数据 | `false` |
| 6 | r_type | 否 | string | 可以指定返回 json 格式的数据 | `json` |

## 附录 1：查询接口支持的字段

按照示例配置 `fields=ip,host,port` 即可。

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
curl -X GET "https://fofa.info/api/v1/search/all?key=your_key&qbase64=dGl0bGU9ImJpbmci"
```

## 响应示例

```json
{
  "error": false, // 是否出现错误
  "consumed_fpoint": 0, // 应扣F点
  "required_fpoints": 0, // 实扣F点
  "size": 244569, // 查询总数量
  "page": 1, // 当前页码
  "mode": "extended",
  "query": "title=\"bing\"", // 查询语句
  "results": [
    ["https://bingchillin.org", "172.67.213.134", "443"],
    ["bingchillin.org", "104.21.69.223", "80"],
    ["76.158.236.234:8080", "76.158.236.234", "8080"],
    ["srkpixelsoft.com", "43.225.55.146", "80"],
    ["https://srkpixelsoft.com", "43.225.55.146", "443"],
    ["www.srkpixelsoft.com", "43.225.55.146", "80"],
    ["https://www.srkpixelsoft.com", "43.225.55.146", "443"],
    ["3.10.194.226", "3.10.194.226", "80"],
    ["3.104.212.139", "3.104.212.139", "80"]
  ]
}
```
