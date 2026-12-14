package desktop

import (
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
)

func TestNormalizePermissions(t *testing.T) {
	got := normalizePermissions([]string{" CAMERA ", "mic", "geo", "clipboard_read", "notification", "unknown", "camera"})
	want := []string{"camera", "microphone", "geolocation", "notifications", "clipboard"}
	if len(got) != len(want) {
		t.Fatalf("normalized = %#v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("normalized[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if len(normalizePermissions(nil)) != 0 {
		t.Fatal("nil permissions should stay empty")
	}
}

func TestSiteKeepLoginModes(t *testing.T) {
	d := &desktopApp{settings: profile.Settings{DefaultKeepLogin: false}}
	if d.siteKeepLogin(profile.Site{LoginMode: "inherit", KeepLogin: true}) {
		t.Fatal("inherit must follow the global default")
	}
	d.settings.DefaultKeepLogin = true
	if !d.siteKeepLogin(profile.Site{LoginMode: "inherit", KeepLogin: false}) {
		t.Fatal("inherit must follow the global default after change")
	}
	if !d.siteKeepLogin(profile.Site{LoginMode: "persist"}) {
		t.Fatal("persist must override global")
	}
	if d.siteKeepLogin(profile.Site{LoginMode: "ephemeral"}) {
		t.Fatal("ephemeral must override global")
	}
	// Legacy sites have no LoginMode and keep their stored value.
	if d.siteKeepLogin(profile.Site{KeepLogin: false}) {
		t.Fatal("legacy KeepLogin=false must stay ephemeral")
	}
	if got := normalizeLoginMode("", false); got != "ephemeral" {
		t.Fatalf("normalizeLoginMode empty false = %q", got)
	}
	if got := normalizeLoginMode("INHERIT", false); got != "inherit" {
		t.Fatalf("normalizeLoginMode inherit = %q", got)
	}
}
