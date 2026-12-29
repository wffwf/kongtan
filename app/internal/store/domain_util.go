package store

import (
	"strconv"

	"fmt"
	"strings"
)

// ---------- 域名规范化与校验（§4.1） ----------

// normalizeDomain 统一小写、去首尾空白与结尾点、只取主机名（支持 URL/端口/userinfo）、
// IDN 转 punycode；拒绝 IP 地址（IPv4/IPv6）。
func normalizeDomain(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("空输入")
	}
	// 提取主机名：strip scheme、userinfo、路径、端口
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.LastIndex(s, "@"); i >= 0 {
		s = s[i+1:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	// IPv6 字面量可能带方括号 + 端口：[::1]:8080
	if strings.HasPrefix(s, "[") {
		if i := strings.Index(s, "]"); i > 0 {
			s = s[1:i]
		}
	} else if strings.Count(s, ":") == 1 { // host:port（IPv6 有多个冒号，跳过）
		s = strings.SplitN(s, ":", 2)[0]
	}
	s = strings.TrimSuffix(s, ".")
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" {
		return "", fmt.Errorf("无法解析出主机名")
	}
	if isIPAddr(s) {
		return "", fmt.Errorf("不支持 IP 地址输入（仅接受域名）")
	}
	if err := validateHost(s); err != nil {
		return "", err
	}
	return toPunycode(s), nil
}

func isIPAddr(s string) bool {
	// 仅支持 IPv4：4 段，每段数值 0-255（IPv6 不在支持范围）
	if strings.Count(s, ".") != 3 {
		return false
	}
	for _, p := range strings.Split(s, ".") {
		if p == "" || len(p) > 3 {
			return false
		}
		v := 0
		for _, c := range p {
			if c < '0' || c > '9' {
				return false
			}
			v = v*10 + int(c-'0')
		}
		if len(p) > 1 && p[0] == '0' {
			return false
		}
		if v > 255 {
			return false
		}
	}
	return true
}

func validateHost(host string) error {
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return fmt.Errorf("域名至少需要两段（如 example.com）")
	}
	for i, lb := range labels {
		if lb == "" {
			if i == len(labels)-1 {
				return fmt.Errorf("域名以点结尾无效")
			}
			return fmt.Errorf("域名含空标签")
		}
		if len(lb) > 63 {
			return fmt.Errorf("域名标签超长")
		}
		for _, c := range lb {
			ok := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c > 127
			if !ok {
				return fmt.Errorf("域名含非法字符 %q", string(c))
			}
		}
		if strings.HasPrefix(lb, "-") || strings.HasSuffix(lb, "-") {
			return fmt.Errorf("域名标签不能以连字符开头或结尾")
		}
	}
	return nil
}

// toPunycode IDN 转 punycode（自实现，零依赖）：
// 非 ASCII 标签按 RFC 3492 编码并加 xn-- 前缀。
func toPunycode(host string) string {
	labels := strings.Split(host, ".")
	out := make([]string, len(labels))
	for i, lb := range labels {
		asciiOnly := true
		for _, c := range lb {
			if c > 127 {
				asciiOnly = false
				break
			}
		}
		if asciiOnly {
			out[i] = lb
			continue
		}
		out[i] = "xn--" + punycodeEncode(lb)
	}
	return strings.Join(out, ".")
}

// punycodeEncode 实现 RFC 3492 BOYR-MOORE-HORSEPROFILE 编码（punycode）。
func punycodeEncode(s string) string {
	const (
		base        = 36
		tmin        = 1
		tmax        = 26
		skew        = 38
		damp        = 700
		initialBias = 72
		initialN    = 128
		delimiter   = '-'
	)
	adapt := func(delta, numpoints int, firsttime bool) int {
		if firsttime {
			delta /= damp
		} else {
			delta >>= 1
		}
		delta += delta / numpoints
		k := 0
		for delta > ((base-tmin)*tmax)/2 {
			delta /= base - tmin
			k += base
		}
		return k + (base-tmin+1)*delta/(delta+skew)
	}
	input := []rune(s)
	output := []rune{}
	b := 0
	for _, r := range input {
		if r < 128 {
			output = append(output, r)
			b++
		}
	}
	h := b
	if b > 0 {
		output = append(output, delimiter)
	}
	n := initialN
	delta := 0
	bias := initialBias
	for h < len(input) {
		var m int32 = -1
		for _, r := range input {
			if int(r) >= n && (m == -1 || int(r) < int(m)) {
				m = r
			}
		}
		delta += (int(m) - n) * (h + 1)
		if delta < 0 {
			return s // 不可编码，返回原文
		}
		n = int(m)
		for _, r := range input {
			if int(r) < n {
				delta++
			}
			if int(r) == n {
				q := delta
				for k := base; ; k += base {
					t := k - bias
					if t < tmin {
						t = tmin
					} else if t > tmax {
						t = tmax
					}
					if q < t {
						break
					}
					output = append(output, digitEncode(t+(q-t)%(base-t)))
					q = (q - t) / (base - t)
				}
				output = append(output, digitEncode(q))
				bias = adapt(delta, h+1, h == b)
				delta = 0
				h++
			}
		}
		delta++
		n++
	}
	return string(output)
}

func digitEncode(d int) rune {
	if d < 26 {
		return rune('a' + d)
	}
	return rune('0' + d - 26)
}

// PunyTest 供测试验证 punycode 编码。
func PunyTest(s string) string { return toPunycode(strings.ToLower(s)) }

// isIPv4CIDR 校验 IPv4 段格式：a.b.c.d/前缀长度(0-32)，IP 部分须合法。
func isIPv4CIDR(s string) bool {
	ip, prefix, ok := strings.Cut(s, "/")
	if !ok || !isIPAddr(ip) {
		return false
	}
	pv, err := strconv.Atoi(prefix)
	if err != nil || pv < 0 || pv > 32 {
		return false
	}
	return true
}

// ValidateIPOrCIDR 校验 IPv4/CIDR 字面量。
func ValidateIPOrCIDR(s string) error {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "."))
	if isIPAddr(s) {
		return nil
	}
	if isIPv4CIDR(s) {
		return nil
	}
	return fmt.Errorf("非法 IPv4/CIDR 格式: %s", s)
}

// AssetType 识别输入的资产类型（domain/ip/cidr）。
func AssetType(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.Contains(s, "://") { // URL 形态：提取主机名再判
		s = s[strings.Index(s, "://")+3:]
		if i := strings.IndexAny(s, "/?#"); i >= 0 {
			s = s[:i]
		}
	}
	s = strings.ToLower(strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(s), "/"), "."))
	if strings.Contains(s, "/") && isIPv4CIDR(s) {
		return "cidr"
	}
	if isIPAddr(s) {
		return "ip"
	}
	if isIPv4CIDR(s) {
		return "cidr"
	}
	return "domain"
}
