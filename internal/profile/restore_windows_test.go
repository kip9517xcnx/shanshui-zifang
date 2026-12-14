//go:build windows

package profile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func TestLegacyProfileRestoreRoundTrip(t *testing.T) {
	for _, mode := range []string{"DPAPI", "portable"} {
		t.Run(mode, func(t *testing.T) {
			const legacyID = "example-tunnel"
			const portablePassword = "test-portable-fixture"
			path := filepath.Join(t.TempDir(), "profiles.dpapi")
			legacy := State{
				Version: 2,
				Profiles: []Profile{{
					ID: legacyID, Name: "原隧道", Host: "ssh.example.test", Port: 22, User: "test",
					AuthType: "password", Password: "test-fixture", AutoConnectOnNextStart: true,
					Forwards: []Forward{{LocalPort: 18080, RemoteHost: "internal.example.test", RemotePort: 80}},
				}},
				Sites:            []Site{{ID: "bookmark", Name: "原书签", TunnelID: legacyID, URL: "https://example.test/"}},
				TunnelWhitelists: map[string][]string{legacyID: {"static.example.test"}},
				TunnelWindows:    map[string]WindowPlacement{legacyID: {X: 15, Y: 25, Width: 850, Height: 625}},
			}
			plain, err := json.Marshal(legacy)
			if err != nil {
				t.Fatal(err)
			}
			open := Open
			var encrypted []byte
			if mode == "portable" {
				encrypted, _, err = portablevault.Seal(plain, portablePassword, portablevault.DefaultParams())
				open = func(path string) (*Store, error) { return OpenPortable(path, portablePassword) }
			} else {
				encrypted, err = securestore.Protect(plain)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, encrypted, 0o600); err != nil {
				t.Fatal(err)
			}
			openStore := func(path string) *Store {
				t.Helper()
				s, err := open(path)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(s.Close)
				return s
			}
			check := func(s *Store, bookmark string, whitelist []string, port int) {
				t.Helper()
				sites := s.Sites()
				if len(sites) != 1 || sites[0].Name != bookmark || sites[0].URL != legacy.Sites[0].URL || SiteBrowserID(sites[0]) != legacyID {
					t.Fatalf("bookmark = %+v", sites)
				}
				if got := s.BrowserWhitelist(legacyID); !slices.Equal(got, whitelist) {
					t.Fatalf("whitelist = %v, want %v", got, whitelist)
				}
				if got, ok := s.BrowserWindowPlacement(legacyID); !ok || got != legacy.TunnelWindows[legacyID] {
					t.Fatalf("window placement = %+v", got)
				}
				rule, ok := findForward(s.ForwardRules(), "fwd-"+legacyID+"-0")
				if !ok || !rule.AutoStart || rule.LocalPort != port || rule.ServerID != "srv-"+legacyID {
					t.Fatalf("forward = %+v", rule)
				}
				browser, ok := findBrowser(s.Browsers(), legacyID)
				identity := browseridentity.For(browser.ID, browser.RouteID)
				if !ok || browser.LegacyTunnelID != legacyID || !identity.AllowExternal ||
					identity.WebViewIdentity != legacyID || identity.TaskbarID != legacyID || identity.DataDirKey != browseridentity.HostDirKey(legacyID) {
					t.Fatalf("browser identity = %+v", identity)
				}
				profiles := s.Profiles()
				if len(profiles) != 1 || len(profiles[0].Forwards) != 1 || profiles[0].Forwards[0].LocalPort != 18080 {
					t.Fatal("the legacy snapshot changed")
				}
			}
			store := openStore(path)
			if report, err := store.MigrateRoutes(); err != nil || !report.Migrated {
				t.Fatalf("migration report = %+v, err = %v", report, err)
			}
			check(store, "原书签", []string{"static.example.test"}, 18080)
			site := store.Sites()[0]
			site.Name = "已编辑书签"
			if err := store.PutSite(site); err != nil {
				t.Fatal(err)
			}
			if err := store.SetBrowserWhitelist(legacyID, []string{"new.example.test"}); err != nil {
				t.Fatal(err)
			}
			rule := store.ForwardRules()[0]
			rule.LocalPort = 18081
			if err := store.PutForwardRule(rule); err != nil {
				t.Fatal(err)
			}
			store.Close()
			reopened := openStore(path)
			if report, err := reopened.MigrateRoutes(); err != nil || report.Migrated {
				t.Fatalf("reopen report = %+v, err = %v", report, err)
			}
			check(reopened, "已编辑书签", []string{"new.example.test"}, 18081)
			reopened.Close()

			backup, err := os.ReadFile(path + ".pre-route.bak")
			if err != nil || !bytes.Equal(backup, encrypted) {
				t.Fatalf("original migration backup changed: %v", err)
			}
			if err := StageRestore(path, backup, portablePassword); err != nil {
				t.Fatal(err)
			}
			if err := ApplyPendingRestore(path); err != nil {
				t.Fatal(err)
			}
			check(openStore(path+".pre-restore.bak"), "已编辑书签", []string{"new.example.test"}, 18081)
			restored := openStore(path)
			if report, err := restored.MigrateRoutes(); err != nil || !report.Migrated {
				t.Fatalf("restore report = %+v, err = %v", report, err)
			}
			check(restored, "原书签", []string{"static.example.test"}, 18080)
		})
	}
}

func TestRestoreFailureKeepsEncryptedProfile(t *testing.T) {
	for _, failure := range []string{"backup destination is a directory", "profile cannot be replaced"} {
		t.Run(failure, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "profiles.dpapi")
			original := writeLegacyEncrypted(t, path, State{Version: 3, RouteSchema: routeSchemaVersion})
			replacement := writeLegacyEncrypted(t, filepath.Join(t.TempDir(), "replacement"), State{Version: 3, RouteSchema: routeSchemaVersion, Profiles: []Profile{{ID: "other"}}})
			if err := StageRestore(path, replacement, ""); err != nil {
				t.Fatal(err)
			}
			if failure == "backup destination is a directory" {
				if err := os.Mkdir(path+".pre-restore.bak", 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				// On Windows this handle permits concurrent reads but blocks replacement.
				handle, err := os.Open(path)
				if err != nil {
					t.Fatal(err)
				}
				defer handle.Close()
			}
			if err := ApplyPendingRestore(path); err == nil {
				t.Fatal("restore unexpectedly succeeded")
			}
			current, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(current, original) {
				t.Fatalf("original profile changed: %v", err)
			}
			store, err := Open(path)
			if err != nil {
				t.Fatalf("original profile is unreadable: %v", err)
			}
			store.Close()
			if _, err := os.Stat(path + pendingRestoreSuffix); err != nil {
				t.Fatalf("pending restore disappeared: %v", err)
			}
		})
	}
}

func TestPortableRestoreRequiresProofForExactBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	original := writeLegacyEncrypted(t, path, State{Version: 3, Profiles: []Profile{{ID: "original"}}})
	backup, _, err := portablevault.Seal([]byte(`{"version":3,"profiles":[{"id":"backup"}]}`), "backup-password", portablevault.DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if err = StageRestore(path, backup, "current-password"); err == nil {
		t.Fatal("wrong backup password accepted")
	}
	pending := path + pendingRestoreSuffix
	if err = os.WriteFile(pending, backup, 0600); err != nil {
		t.Fatal(err)
	}
	if err = ApplyPendingRestore(path); err == nil {
		t.Fatal("unverified portable pending accepted")
	}
	if err = StageRestore(path, backup, "backup-password"); err != nil {
		t.Fatal(err)
	}
	changed := bytes.Clone(backup)
	changed[len(changed)-2] ^= 1
	if err = os.WriteFile(pending, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err = ApplyPendingRestore(path); err == nil {
		t.Fatal("proof accepted for different bytes")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, original) {
		t.Fatal("failed candidates replaced current")
	}
	if err = StageRestore(path, backup, "backup-password"); err != nil {
		t.Fatal(err)
	}
	if err = ApplyPendingRestore(path); err != nil {
		t.Fatal(err)
	}
	v, err := OpenPortable(path, "backup-password")
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	if len(v.Profiles()) != 1 || v.Profiles()[0].ID != "backup" {
		t.Fatal("wrong restored payload")
	}
}

func TestRestoreRetriesKeepEarlierRollback(t *testing.T) {
	base := t.TempDir()
	p := filepath.Join(base, "profiles.dpapi")
	original := writeLegacyEncrypted(t, p, State{Version: 3, Profiles: []Profile{{ID: "original"}}})
	previous := writeLegacyEncrypted(t, p+".pre-restore.bak", State{Version: 3, Profiles: []Profile{{ID: "older"}}})
	candidate := writeLegacyEncrypted(t, filepath.Join(base, "candidate"), State{Version: 3, Profiles: []Profile{{ID: "replacement"}}})
	if err := StageRestore(p, candidate, ""); err != nil {
		t.Fatal(err)
	}
	locked, err := os.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	for range 2 {
		if ApplyPendingRestore(p) == nil {
			t.Fatal("published over locked profile")
		}
	}
	for name, want := range map[string][]byte{p: original, p + ".pre-restore.bak": previous, p + pendingRestoreSuffix: candidate} {
		got, err := os.ReadFile(name)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("changed %s: %v", filepath.Base(name), err)
		}
	}
	locked.Close()
	if err = ApplyPendingRestore(p); err != nil {
		t.Fatal(err)
	}
	names, err := filepath.Glob(p + ".pre-restore-*.bak")
	if err != nil || len(names) != 1 {
		t.Fatalf("rollback copies: %v %v", names, err)
	}
	got, err := os.ReadFile(names[0])
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("original not preserved")
	}
}

func TestFailedLegacyBackupCanReadAndRetryBeforeWrite(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profiles.dpapi")
	raw := writeLegacyEncrypted(t, p, State{Version: 2, Profiles: []Profile{{ID: "old"}}})
	backup := p + ".pre-upgrade.bak"
	if err := os.Mkdir(backup, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if len(s.Profiles()) != 1 {
		t.Fatal("read-only access lost")
	}
	if s.Flush() == nil {
		t.Fatal("overwrote legacy data without backup")
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("original modified")
	}
	if err = os.Remove(backup); err != nil {
		t.Fatal(err)
	}
	if err = s.Flush(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(backup)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatal("retry did not preserve original")
	}
}
