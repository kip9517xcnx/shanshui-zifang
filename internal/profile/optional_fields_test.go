package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

// The M45 optional fields must survive a save/reopen cycle, and reading an
// old file without them must keep the safe defaults.
func TestOptionalRouteFieldsRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	disabled := false
	if err := store.PutServer(route.Server{
		ID: "s1", Name: "A", Host: "ssh.internal", Port: 22, User: "u",
		AuthType: route.AuthPassword, Password: "p", AutoConnect: &disabled,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutBrowser(route.Browser{
		ID: "b1", Name: "B", RouteID: "r1", DisableDomainWhitelist: true, SessionRestoreMode: route.SessionRestoreAlways,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Flush(); err != nil {
		t.Fatal(err)
	}
	store.Close()

	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	servers := reopened.Servers()
	if len(servers) != 1 || servers[0].AutoConnectEnabled() {
		t.Fatalf("server auto-connect did not round-trip: %+v", servers)
	}
	browsers := reopened.Browsers()
	if len(browsers) != 1 || !browsers[0].DisableDomainWhitelist || browsers[0].EffectiveSessionRestoreMode() != route.SessionRestoreAlways {
		t.Fatalf("browser optional fields did not round-trip: %+v", browsers)
	}
}

// A server without the field defaults to auto-connect on, both in memory and
// after a reopen.
func TestServerAutoConnectDefaultsOnInStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutServer(route.Server{
		ID: "s1", Name: "A", Host: "ssh.internal", Port: 22, User: "u",
		AuthType: route.AuthPassword, Password: "p",
	}); err != nil {
		t.Fatal(err)
	}
	store.Close()
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	servers := reopened.Servers()
	if len(servers) != 1 || !servers[0].AutoConnectEnabled() {
		t.Fatalf("default server must auto-connect: %+v", servers)
	}
}

// Existing encrypted profiles must retain their browser settings after the
// obsolete engine field is dropped.
func TestBrowserLegacyEngineSettings(t *testing.T) {
	for _, legacy := range []struct {
		name  string
		field string
	}{
		{"no engine", ""},
		{"webview2", `,"engine":"webview2"`},
		{"mullvad", `,"engine":"mullvad"`},
	} {
		t.Run(legacy.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "profiles.dpapi")
			plain := []byte(`{"version":3,"routeSchema":1,"browsers":[{"id":"b1","name":"B","routeId":"r1","sessionRestoreMode":"always","disableDomainWhitelist":true,"legacyTunnelId":"t1"` + legacy.field + `}]}`)
			protected, err := securestore.Protect(plain)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, protected, 0600); err != nil {
				t.Fatal(err)
			}
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			want := route.Browser{ID: "b1", Name: "B", RouteID: "r1", SessionRestoreMode: route.SessionRestoreAlways, DisableDomainWhitelist: true, LegacyTunnelID: "t1"}
			browsers := store.Browsers()
			if len(browsers) != 1 || browsers[0] != want {
				t.Fatalf("legacy browser settings changed: %+v", browsers)
			}
			if err := store.PutBrowser(browsers[0]); err != nil {
				t.Fatal(err)
			}
			protected, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			plain, err = securestore.Unprotect(protected)
			if err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(plain, []byte(`"engine"`)) {
				t.Fatal("saved profile retained an engine choice")
			}
		})
	}
}
