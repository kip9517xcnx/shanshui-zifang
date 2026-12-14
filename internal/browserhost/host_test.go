//go:build windows

package browserhost

import (
	"strings"
	"testing"
)

func TestBrowserHostArgsProxyFailClosed(t *testing.T) {
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", "127.0.0.1:45678")
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "1")
	t.Setenv("SHANSHUI_BROWSERHOST_ARGS", "")
	args := browserHostArgs()
	if !strings.Contains(args, "--proxy-server=http://127.0.0.1:1") {
		t.Fatalf("fail-closed args = %q", args)
	}
	if !strings.Contains(args, "--proxy-bypass-list=127.0.0.1;localhost") {
		t.Fatalf("loopback bypass missing: %q", args)
	}
	if strings.Contains(args, "45678") {
		t.Fatalf("offline tunnel must not use its stale proxy: %q", args)
	}
}

func TestBrowserHostArgsProxyOnline(t *testing.T) {
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", "127.0.0.1:45678")
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")
	t.Setenv("SHANSHUI_BROWSERHOST_ARGS", "")
	args := browserHostArgs()
	if !strings.Contains(args, "--proxy-server=http://127.0.0.1:45678") {
		t.Fatalf("online args = %q", args)
	}
	if strings.Contains(args, "msSmartScreenProtection") == false {
		t.Fatalf("privacy flags missing: %q", args)
	}
	if !strings.Contains(args, "--lang=zh-CN") || !strings.Contains(args, "--accept-lang=zh-CN") {
		t.Fatalf("language flags missing: %q", args)
	}
}

func TestProfileKeyTunnelIdentity(t *testing.T) {
	a := profileKey("内部管理系统", "tunnel-1")
	b := profileKey("监控面板", "tunnel-1")
	c := profileKey("内部管理系统", "tunnel-2")
	if a != b {
		t.Fatalf("sites on the same tunnel must share a profile: %q vs %q", a, b)
	}
	if a == c {
		t.Fatalf("different tunnels shared profile key %q", a)
	}
	legacyA := profileKey("内部管理系统", "")
	legacyB := profileKey("监控面板", "")
	if legacyA == legacyB {
		t.Fatalf("legacy site profiles are not isolated: %q", legacyA)
	}
}

func TestSafeProfileName(t *testing.T) {
	a := safeProfileName("内部管理系统")
	b := safeProfileName("内部管理系统")
	c := safeProfileName("监控面板")
	if a != b {
		t.Fatalf("profile key is not deterministic: %q vs %q", a, b)
	}
	if a == c {
		t.Fatalf("different sites share profile key %q", a)
	}
	if strings.ContainsAny(a, `\/:*?"<>|`) || strings.ContainsFunc(a, func(r rune) bool { return r > 127 }) {
		t.Fatalf("profile key is not filesystem-safe ASCII: %q", a)
	}
}

func TestProfileKeyForPrivacyMode(t *testing.T) {
	persistentA := profileKeyFor("site-a", "tunnel-1", true)
	persistentB := profileKeyFor("site-b", "tunnel-1", true)
	if persistentA != persistentB {
		t.Fatalf("persistent sites on one tunnel must share a profile: %q vs %q", persistentA, persistentB)
	}
	ephemeralA := profileKeyFor("site-a", "tunnel-1", false)
	ephemeralB := profileKeyFor("site-b", "tunnel-1", false)
	if ephemeralA == persistentA {
		t.Fatal("ephemeral site reused the persistent tunnel profile")
	}
	if ephemeralA == ephemeralB {
		t.Fatal("different ephemeral sites share a profile")
	}
	if ephemeralA != profileKeyFor("site-a", "tunnel-1", false) {
		t.Fatal("ephemeral profile key is not deterministic")
	}
}
