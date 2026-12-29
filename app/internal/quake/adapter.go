package quake

import (
	"encoding/json"

	"kongtan/internal/crawler"
	"kongtan/internal/store"
)

// QuakeAdapter 把 *Client 适配为 crawler.Client（字段提取复用 engine 层 done? 不——
// crawler.PageResult 要求统一字段 store.QueryResult；quake 的字段提取在 engine/extract.go，
// 这里把提取器作为参数注入，避免 quake 包反向依赖 engine）。
type QuakeAdapter struct {
	Client *Client
	// Extract quake 原始记录 → 统一字段（由 engine 注入，避免包循环依赖）
	Extract func(rec map[string]any) []store.QueryResult // 一条记录可拆多行（url 多值）
}

func (a *QuakeAdapter) Name() string { return "quake" }

func (a *QuakeAdapter) Count(token, domain string, start, end string, assetType ...string) (crawler.CountResult, error) {
	r, err := a.Client.Count(token, domain, start, end, assetType...)
	return crawler.CountResult{Total: r.Total}, err
}

func (a *QuakeAdapter) ScrollFirst(token, domain string, size int, start, end string, limit int, assetType ...string) (crawler.PageResult, error) {
	sp, err := a.Client.ScrollFirst(token, domain, size, start, end, limit, assetType...)
	if err != nil {
		return crawler.PageResult{}, err
	}
	return a.toPage(sp), nil
}

func (a *QuakeAdapter) ScrollNext(token string, domain string, size int, start, end string, limit int, nextToken string, assetType ...string) (crawler.PageResult, error) {
	if nextToken == "" {
		return crawler.PageResult{}, nil
	}
	// quake scroll 翻页：body 参数不可变，这里用与首页一致的参数 + 游标
	sp, err := a.Client.ScrollNext(token, map[string]any{
		"query": BuildQuery(domain),
		"size":  clampQSize(size, limit),
	}, nextToken)
	if err != nil {
		return crawler.PageResult{}, err
	}
	return a.toPage(sp), nil
}

func (a *QuakeAdapter) UserInfo(token string) (crawler.CreditInfo, error) {
	info, err := a.Client.UserInfo(token)
	return crawler.CreditInfo{
		Primary:   info.Credit,
		Secondary: info.PersistentCredit,
		Baned:     info.Baned,
		Username:  info.Username,
		BanStatus: info.BanStatus,
	}, err
}

func (a *QuakeAdapter) toPage(sp ScrollPage) crawler.PageResult {
	out := crawler.PageResult{NextToken: sp.PaginationID}
	for _, rec := range sp.Records {
		out.Records = append(out.Records, a.Extract(rec)...)
		if b, err := json.Marshal(rec); err == nil {
			out.Raw = append(out.Raw, b)
		}
	}
	return out
}

func clampQSize(size, limit int) int {
	if limit > 0 && size > limit {
		return limit
	}
	if size < 1 {
		return 1
	}
	return size
}
