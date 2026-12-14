package browserpolicy

import (
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Rule is an exact host rule. A hostname rule also permits its descendants:
// "www.baidu.com" allows "abc.www.baidu.com", but not "baidu.com" or
// "cdn.baidu.com". IP rules are exact only.
type Rule struct {
	Value string
	IP    bool
}

// Origin returns the scheme, host and effective port of an HTTP(S) URL.
func Origin(u *url.URL) string {
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return scheme + "://" + net.JoinHostPort(host, port)
}

func NormalizeHost(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.TrimSuffix(value, ".")
	return value
}

func NewRule(value string) Rule {
	value = NormalizeHost(value)
	return Rule{Value: value, IP: net.ParseIP(value) != nil}
}

func RuleFromURL(raw string) (Rule, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return Rule{}, false
	}
	return NewRule(u.Hostname()), true
}

func (r Rule) Valid() bool {
	if r.Value == "" {
		return false
	}
	return r.IP || strings.Contains(r.Value, ".") || r.Value == "localhost"
}

func (r Rule) Allows(host string) bool {
	host = NormalizeHost(host)
	if host == "" || r.Value == "" {
		return false
	}
	if r.IP {
		return host == r.Value
	}
	return host == r.Value || strings.HasSuffix(host, "."+r.Value)
}

func Allows(rules []Rule, host string) bool {
	for _, rule := range rules {
		if rule.Allows(host) {
			return true
		}
	}
	return false
}

// NormalizeValues trims, lowercases, deduplicates and drops invalid entries.
// The result is suitable for persistence and for building rules.
func NormalizeValues(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		var rule Rule
		if strings.Contains(value, "://") {
			parsed, ok := RuleFromURL(value)
			if !ok {
				continue
			}
			rule = parsed
		} else {
			if strings.ContainsAny(value, "/?#") {
				continue
			}
			rule = NewRule(value)
		}
		if !rule.Valid() {
			continue
		}
		if _, ok := seen[rule.Value]; ok {
			continue
		}
		seen[rule.Value] = struct{}{}
		out = append(out, rule.Value)
	}
	return out
}

// ValidateValues reports the first entry that cannot be stored, so the UI can
// reject it instead of silently dropping it. Every value accepted by
// NormalizeValues passes; any * is reported because the dialog states that
// wildcards are unsupported.
func ValidateValues(values []string) error {
	for _, value := range values {
		raw := strings.TrimSpace(value)
		if raw == "" {
			continue
		}
		if strings.Contains(raw, "*") {
			return fmt.Errorf("不支持 * 通配符：%s", raw)
		}
		var rule Rule
		if strings.Contains(raw, "://") {
			parsed, ok := RuleFromURL(raw)
			if !ok {
				return fmt.Errorf("无效的域名或 IP：%s", raw)
			}
			rule = parsed
		} else {
			if strings.ContainsAny(raw, "/?#") {
				return fmt.Errorf("无效的域名或 IP：%s", raw)
			}
			rule = NewRule(raw)
		}
		if !rule.Valid() {
			return fmt.Errorf("无效的域名或 IP：%s", raw)
		}
	}
	return nil
}

// IsLoopback reports whether host is a loopback IP or localhost.
func IsLoopback(host string) bool {
	host = NormalizeHost(host)
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// IsLocalTarget reports whether host must stay closed even when domain checks are
// off: localhost and *.localhost names, loopback and unspecified addresses (0.0.0.0,
// ::), link-local addresses (169.254.0.0/16, fe80::/10) where cloud metadata
// services listen, IPv4 shorthand such as 127.1, 2130706433 or 0x7f000001, and an
// empty host. Private LAN addresses are not included, because the route is what
// reaches them. Only literal addresses and local names are checked here; a
// public-looking name that resolves to one of these addresses is not caught.
func IsLocalTarget(host string) bool {
	host = strings.Trim(NormalizeHost(host), "[]")
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	if host == "" || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return endsInNumericLabel(host)
	}
	return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast()
}

// endsInNumericLabel reports whether the last dot-separated label starts with a
// digit. No top-level domain does, so such a name is an address form, not a site.
func endsInNumericLabel(host string) bool {
	last := host
	if i := strings.LastIndexByte(host, '.'); i >= 0 {
		last = host[i+1:]
	}
	return last != "" && last[0] >= '0' && last[0] <= '9'
}
