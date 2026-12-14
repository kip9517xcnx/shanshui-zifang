package desktop

import (
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
)

func TestPersistDomainAllow(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(profile.Site{
		ID: "s1", Name: "示例", TunnelID: "t1", URL: "https://site.test/",
		KeepLogin: true, AllowHosts: []string{"a.test"},
	}); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store}
	prompt := browserclient.DomainPrompt{TunnelID: "t1", TabName: "示例", Host: "b.test", URL: "https://b.test/"}
	if !d.persistDomainAllow(prompt) {
		t.Fatal("persistDomainAllow returned false")
	}
	got := store.TunnelWhitelist("t1")
	if len(got) != 2 || got[0] != "a.test" || got[1] != "b.test" {
		t.Fatalf("tunnel whitelist = %#v", got)
	}
	// Re-saving the same host must not duplicate it.
	if !d.persistDomainAllow(prompt) {
		t.Fatal("second persistDomainAllow returned false")
	}
	if got := store.TunnelWhitelist("t1"); len(got) != 2 {
		t.Fatalf("duplicate tunnel whitelist = %#v", got)
	}
}

func TestPersistDomainAllowRejectsUnknownSite(t *testing.T) {
	d := &desktopApp{}
	if d.persistDomainAllow(browserclient.DomainPrompt{TunnelID: "t1", TabName: "missing", Host: "b.test"}) {
		t.Fatal("nil store must not persist")
	}
}

func TestDomainChoiceFromReplacedHostCannotPersistGrant(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.PutSite(profile.Site{ID: "site", Name: "site", TunnelID: "A", URL: "https://site.test/"}); err != nil {
		t.Fatal(err)
	}
	old, replacement := &browserclient.Host{}, &browserclient.Host{}
	d := &desktopApp{store: store, browserTunnelHost: map[string]string{"A": "A"},
		browserHosts: map[string]*browserHostSlot{"A": {browserID: "A", host: replacement}},
	}
	d.applyBrowserDomainChoice(old, browserclient.DomainChoice{TunnelID: "A", TabID: "t1", TabName: "site", Host: "stale.test", URL: "https://stale.test/", Decision: "allow-always"})
	for _, host := range store.BrowserWhitelist("A") {
		if host == "stale.test" {
			t.Fatal("a retired controller changed the current instance's grants")
		}
	}
}
