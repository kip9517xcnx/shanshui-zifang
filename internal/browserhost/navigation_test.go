//go:build windows

package browserhost

import (
	"strings"
	"testing"
)

func TestNavigationPolicyLocalOrigin(t *testing.T) {
	policy, err := NewNavigationPolicy("http://127.0.0.1:18080/app")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://127.0.0.1:18080/",
		"http://127.0.0.1:18080/login?next=/",
		"about:blank",
		"data:text/html,<b>blocked</b>",
	} {
		if allowed, reason := policy.Allows(raw); !allowed {
			t.Fatalf("expected %q allowed, got %q", raw, reason)
		}
	}
	for _, raw := range []string{
		"http://127.0.0.1:18081/",
		"https://127.0.0.1:18080/",
		"https://example.com/",
		"file:///C:/Windows/win.ini",
		"javascript:alert(1)",
	} {
		if allowed, _ := policy.Allows(raw); allowed {
			t.Fatalf("expected %q blocked", raw)
		}
	}
}

func TestNavigationPolicyWhitelist(t *testing.T) {
	policy, err := NewNavigationPolicyWithHosts("http://127.0.0.1:18080/app", []string{"www.baidu.com", "192.168.1.5"})
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://127.0.0.1:18080/",
		"https://www.baidu.com/",
		"https://abc.www.baidu.com/login",
		"http://192.168.1.5/",
	} {
		if allowed, reason := policy.Allows(raw); !allowed {
			t.Fatalf("expected %q allowed, got %q", raw, reason)
		}
	}
	for _, raw := range []string{
		"https://baidu.com/",
		"https://cdn.baidu.com/",
		"https://www.baidu.com.evil.com/",
		"https://192.168.1.6/",
	} {
		if allowed, _ := policy.Allows(raw); allowed {
			t.Fatalf("expected %q blocked", raw)
		}
	}
	if allowed, reason := policy.AllowsResource("https://www.baidu.com/app.js"); !allowed {
		t.Fatalf("whitelisted resource blocked: %q", reason)
	}
	if allowed, _ := policy.AllowsResource("https://cdn.example.com/app.js"); allowed {
		t.Fatal("non-whitelisted resource should be blocked")
	}

	policy.SetAllowHosts([]string{"cdn.example.com"})
	if allowed, _ := policy.Allows("https://www.baidu.com/"); allowed {
		t.Fatal("removed whitelist entry is still allowed")
	}
	if allowed, _ := policy.AllowsResource("https://cdn.example.com/app.js"); !allowed {
		t.Fatal("updated whitelist entry is not allowed")
	}
}

func TestNavigationPolicyLoopbackWhitelistDoesNotWidenPorts(t *testing.T) {
	policy, err := NewNavigationPolicyWithHosts("http://127.0.0.1:18080/app", []string{"127.0.0.1", "localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if allowed, _ := policy.Allows("http://127.0.0.1:18080/other"); !allowed {
		t.Fatal("initial loopback origin should be allowed")
	}
	for _, raw := range []string{
		"http://127.0.0.1:18081/admin",
		"http://localhost:54321/",
		"http://127.0.0.2:18080/",
	} {
		if allowed, _ := policy.Allows(raw); allowed {
			t.Fatalf("%q must not be allowed through a loopback whitelist entry", raw)
		}
		if allowed, _ := policy.AllowsResource(raw); allowed {
			t.Fatalf("resource %q must not be allowed through a loopback whitelist entry", raw)
		}
	}
}

func TestBlockPageEscapesTarget(t *testing.T) {
	html := blockPageHTML(`https://example.com/?q=<script>`, `外部 origin`, false)
	if strings.Contains(html, "<script>") {
		t.Fatal("block page contains unescaped target")
	}
	if !strings.Contains(html, "https://example.com/?q=&lt;script&gt;") {
		t.Fatal("block page missing escaped target")
	}
}

func TestNavigationPolicyResources(t *testing.T) {
	policy, err := NewNavigationPolicy("http://127.0.0.1:18080/app")
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://127.0.0.1:18080/assets/app.js",
		"http://127.0.0.1:18080/api/data",
		"blob:http://127.0.0.1:18080/1234",
		"data:image/png;base64,AAAA",
	} {
		if allowed, reason := policy.AllowsResource(raw); !allowed {
			t.Fatalf("expected resource %q allowed, got %q", raw, reason)
		}
	}
	for _, raw := range []string{
		"https://cdn.example.com/app.js",
		"http://127.0.0.1:18081/api",
		"ws://127.0.0.1:18080/socket",
		"wss://example.com/socket",
		"file:///C:/secret",
	} {
		if allowed, _ := policy.AllowsResource(raw); allowed {
			t.Fatalf("expected resource %q blocked", raw)
		}
	}
}

func TestHostBlockedStats(t *testing.T) {
	host := &Host{}
	host.recordBlocked("https://cdn.example.com/a.js", "外部子资源")
	host.recordBlocked("https://cdn.example.com/b.js", "外部子资源")
	if got := host.BlockedCount(); got != 2 {
		t.Fatalf("blocked count = %d", got)
	}
	target, reason := host.LastBlocked()
	if target == "" || reason == "" {
		t.Fatalf("last blocked = %q, %q", target, reason)
	}
}

func TestNavigationPolicyLocalOrigins(t *testing.T) {
	policy, err := NewNavigationPolicyWithHosts("http://127.0.0.1:19080", nil)
	if err != nil {
		t.Fatal(err)
	}
	policy.SetLocalOrigins([]string{
		"http://127.0.0.1:19081",
		"https://127.0.0.1:19081",
		"http://127.0.0.1:19082",
	})
	for _, raw := range []string{
		"http://127.0.0.1:19080/",
		"http://127.0.0.1:19081/",
		"https://127.0.0.1:19081/",
		"http://127.0.0.1:19082/",
	} {
		if ok, reason := policy.Allows(raw); !ok {
			t.Fatalf("%q should be allowed: %s", raw, reason)
		}
		if ok, reason := policy.AllowsResource(raw); !ok {
			t.Fatalf("resource %q should be allowed: %s", raw, reason)
		}
	}
	for _, raw := range []string{
		"http://127.0.0.1:19083/",
		"http://localhost:19081/",
		"http://example.com/",
	} {
		if ok, _ := policy.Allows(raw); ok {
			t.Fatalf("%q should not be allowed", raw)
		}
	}
	policy.SetLocalOrigins(nil)
	if ok, _ := policy.Allows("http://127.0.0.1:19081/"); ok {
		t.Fatal("cleared local origins still allowed")
	}
}
