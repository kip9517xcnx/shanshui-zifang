package desktop

import (
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestHostKeyForTunnel(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(profile.Site{
		ID: "local", Name: "本地", TunnelID: "tunnel-local",
		URL: "http://127.0.0.1:18080/", LoginMode: "persist",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(profile.Site{
		ID: "whitelist", Name: "白名单", TunnelID: "tunnel-external",
		URL: "http://127.0.0.1:18081/", AllowHosts: []string{"cdn.example.com"}, LoginMode: "persist",
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(profile.Site{
		ID: "external", Name: "外部", TunnelID: "tunnel-url",
		URL: "https://example.com/", LoginMode: "persist",
	}); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store}
	if got := d.hostKeyForTunnel("tunnel-local"); got != "tunnel-local" {
		t.Fatalf("local-only host key = %q", got)
	}
	if got := d.hostKeyForTunnel("tunnel-empty"); got != "tunnel-empty" {
		t.Fatalf("empty tunnel host key = %q", got)
	}
	if got := d.hostKeyForTunnel("tunnel-external"); got != "tunnel-external" {
		t.Fatalf("whitelist host key = %q", got)
	}
	if got := d.hostKeyForTunnel("tunnel-url"); got != "tunnel-url" {
		t.Fatalf("external URL host key = %q", got)
	}
	if d.hostKeyForTunnel("tunnel-local") == d.hostKeyForTunnel("tunnel-empty") {
		t.Fatal("two tunnels share a browser host key")
	}
}

func TestBrowserTabOptionsAllowExternalOnlyWithRoute(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutBrowser(route.Browser{ID: "browser-a", Name: "A", RouteID: "route-a"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutBrowser(route.Browser{ID: "local", Name: "本地"}); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store}
	if !d.sessionTabOptions("browser-a", true).AllowExternal {
		t.Fatal("route browser did not enable external navigation")
	}
	if d.sessionTabOptions("local", true).AllowExternal {
		t.Fatal("local-only browser enabled external navigation")
	}
}
