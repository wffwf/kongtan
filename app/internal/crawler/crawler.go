// Package crawler 定义多测绘平台的统一客户端接口：engine 只依赖接口，按 api_keys.platform 分发。
package crawler

import (
	"encoding/json"
	"errors"
	"net"
	"strings"

	"kongtan/internal/store"
)

// PageResult 深度查询单页结果：records 为平台无关的统一字段记录。
type PageResult struct {
	Records   []store.QueryResult // 统一字段明细（已提取）
	NextToken string              // 下一页游标（Quake: pagination_id；FOFA: next id）；空 = 无下一页
	Raw       []json.RawMessage   // 平台原始记录（未提取，用于归档；可为空）
}

// CountResult 计数预检结果。
type CountResult struct {
	Total int64
}

// CreditInfo 账户余额/配额（平台各字段尽力填充，Total() 为可比对的合计）。
type CreditInfo struct {
	Primary   int64  `json:"primary"`    // 主余额（Quake: credit；FOFA: fofa_point）
	Secondary int64  `json:"secondary"`  // 次余额（Quake: persistent_credit；FOFA: remain_free_point）
	QuotaText string `json:"quota_text"` // 配额说明（FOFA: 月度查询次数/返回数量；Quake: 空）
	Baned     bool   `json:"baned"`
	Username  string `json:"username"`
	BanStatus string `json:"ban_status"`
}

func (i CreditInfo) Total() int64 { return i.Primary + i.Secondary }

// Client 单个测绘平台的客户端接口。实现：quake.Client、fofa.Client。
// 语义约定（与 quake 版一致）：
//   - Count：预检（不拉明细），时间窗 start/end 为空串表示全量；
//   - ScrollFirst/ScrollNext：深度翻页，除游标外参数不可变由实现方保证；
//   - UserInfo：余额查询，免积分/配额。
type Client interface {
	Name() string // "quake" / "fofa"，与 api_keys.platform 取值一致
	Count(token, domain string, start, end string, assetType ...string) (CountResult, error)
	ScrollFirst(token, domain string, size int, start, end string, limit int, assetType ...string) (PageResult, error)
	ScrollNext(token string, domain string, size int, start, end string, limit int, nextToken string, assetType ...string) (PageResult, error)
	UserInfo(token string) (CreditInfo, error)
}

// IsTemporary 统一临时错误判定：任一已注册平台的临时错误（限速/5xx/网络）。
// 实现方各自提供 IsTemporary；此处按 error 字符串与类型做归一化兜底。
func IsTemporary(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	for _, kw := range []string{"q3005", "限速", "验证码", "45012", "速度过快", "429", "Too Many Requests",
		"connection refused", "i/o timeout", "EOF", "proxyconnect", "HTTP 5"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	return false
}
