package browserpolicy

import "testing"

func TestHostRuleAllowsDescendantsButNotParentOrSibling(t *testing.T) {
	rule := NewRule("www.baidu.com")
	for _, host := range []string{"www.baidu.com", "abc.www.baidu.com", "a.b.www.baidu.com", "WWW.BAIDU.COM.", "abc.www.baidu.com."} {
		if !rule.Allows(host) {
			t.Fatalf("%q should be allowed by %q", host, rule.Value)
		}
	}
	for _, host := range []string{"baidu.com", "cdn.baidu.com", "www.baidu.com.evil.com", "xwww.baidu.com"} {
		if rule.Allows(host) {
			t.Fatalf("%q should be rejected by %q", host, rule.Value)
		}
	}
}

func TestIPRuleIsExact(t *testing.T) {
	rule := NewRule("192.168.1.5")
	if !rule.Allows("192.168.1.5") {
		t.Fatal("exact IP should be allowed")
	}
	for _, host := range []string{"192.168.1.6", "10.0.0.1", "192.168.1.5.example.com"} {
		if rule.Allows(host) {
			t.Fatalf("%q should be rejected by IP rule", host)
		}
	}
}

func TestRuleFromURL(t *testing.T) {
	rule, ok := RuleFromURL("https://abc.www.baidu.com/path")
	if !ok || rule.Value != "abc.www.baidu.com" || rule.IP {
		t.Fatalf("rule = %+v ok=%v", rule, ok)
	}
	ipRule, ok := RuleFromURL("http://127.0.0.1:19080/")
	if !ok || !ipRule.IP || ipRule.Value != "127.0.0.1" {
		t.Fatalf("ip rule = %+v ok=%v", ipRule, ok)
	}
}

func TestNormalizeValues(t *testing.T) {
	got := NormalizeValues([]string{
		" WWW.Example.com. ", "www.example.com", "bad", "192.168.1.5",
		"https://cdn.example.com/a.js", "cdn.example.com",
	})
	want := []string{"www.example.com", "192.168.1.5", "cdn.example.com"}
	if len(got) != len(want) {
		t.Fatalf("normalized = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalized[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}

func TestIsLoopback(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "127.0.0.2", "::1", "localhost", "LOCALHOST."} {
		if !IsLoopback(host) {
			t.Fatalf("%q should be loopback", host)
		}
	}
	for _, host := range []string{"192.168.1.1", "10.0.0.1", "example.com", ""} {
		if IsLoopback(host) {
			t.Fatalf("%q should not be loopback", host)
		}
	}
}
