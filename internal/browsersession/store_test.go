//go:build windows

package browsersession

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func TestTunnelSessionDirtyAndCleanRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browser-session.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.Dirty("t1") || len(store.Tabs("t1")) != 0 {
		t.Fatal("new session should be clean and empty")
	}
	if err := store.BeginRun(); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTunnelTabs("t1", []Tab{
		{TunnelName: "隧道一", SiteName: "站点 A", URL: "http://127.0.0.1:18080/", KeepLogin: true},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetTunnelTabs("t2", []Tab{
		{TunnelName: "隧道二", SiteName: "临时", URL: "https://example.com/"},
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("session file is empty")
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reopened.Dirty("t1") || !reopened.Dirty("t2") {
		t.Fatal("dirty flags did not survive reopen")
	}
	got := reopened.Tabs("t1")
	if len(got) != 1 || got[0].SiteName != "站点 A" || !got[0].KeepLogin {
		t.Fatalf("t1 tabs = %#v", got)
	}
	if err := reopened.MarkTunnelClean("t1"); err != nil {
		t.Fatal(err)
	}
	if reopened.Dirty("t1") || len(reopened.Tabs("t1")) != 0 {
		t.Fatal("t1 was not marked clean")
	}
	if !reopened.Dirty("t2") {
		t.Fatal("cleaning t1 also cleaned t2")
	}
	if err := reopened.MarkClean(); err != nil {
		t.Fatal(err)
	}
	clean, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if clean.Dirty("t1") || clean.Dirty("t2") || len(clean.AllTabs()) != 0 {
		t.Fatalf("clean session = t1=%v t2=%v tabs=%#v", clean.Dirty("t1"), clean.Dirty("t2"), clean.AllTabs())
	}
}

func TestLegacySessionMigratesToTunnelSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browser-session.dpapi")
	legacy := State{
		Version: 1,
		Dirty:   true,
		Tabs: []Tab{
			{TunnelID: "t1", SiteName: "A", URL: "http://127.0.0.1:18080/"},
			{TunnelID: "t1", SiteName: "B", URL: "http://127.0.0.1:18081/"},
			{TunnelID: "t2", SiteName: "C", URL: "https://example.com/"},
		},
	}
	plain, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	protected, err := securestore.Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, protected, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Tabs("t1")) != 2 || len(reopened.Tabs("t2")) != 1 {
		t.Fatalf("migrated tabs = t1:%#v t2:%#v", reopened.Tabs("t1"), reopened.Tabs("t2"))
	}
	if !reopened.Dirty("t1") || !reopened.Dirty("t2") {
		t.Fatal("legacy dirty flag was not migrated")
	}
}

func TestSessionRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browser-session.dpapi")
	if err := os.WriteFile(path, []byte("not-dpapi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("corrupt session file was accepted")
	}
}

func TestOpenForRunResumesSavingAfterUnreadableSnapshot(t *testing.T) {
	for _, tc := range []struct{ name, json string }{
		{"invalid DPAPI", ""},
		{"invalid JSON", "{"},
		{"invalid field after partial decode", `{"version":2,"sessions":{"partial":{"dirty":true,"tabs":[{"url":"http://partial.invalid"}]},"invalid":true}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "browser-session.dpapi")
			raw := []byte("unreadable DPAPI fixture")
			if tc.json != "" {
				var err error
				raw, err = securestore.Protect([]byte(tc.json))
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			store, backup, err := OpenForRun(path)
			if err != nil || store == nil || backup == "" || len(store.AllTabs()) != 0 {
				t.Fatalf("failed to initialize a fresh store: backup=%q err=%v", backup, err)
			}
			if filepath.Dir(backup) != filepath.Dir(path) {
				t.Fatal("backup outside session directory")
			}
			tabs := []Tab{{TunnelID: "browser", SiteName: "fixture", URL: "https://example.test/restore"}}
			if err = store.SetTunnelTabs("browser", tabs); err != nil {
				t.Fatal(err)
			}
			reopened, again, err := OpenForRun(path)
			if err != nil || again != "" || !reopened.Dirty("browser") || !slices.Equal(reopened.Tabs("browser"), tabs) {
				t.Fatalf("new tabs failed to survive restart: %v", err)
			}
			preserved, err := os.ReadFile(backup)
			if err != nil || !bytes.Equal(preserved, raw) {
				t.Fatalf("old snapshot not preserved: %v", err)
			}
		})
	}
}

func TestOpenForRunRetainsOriginalIfRecoveryCannotFinish(t *testing.T) {
	path := filepath.Join(t.TempDir(), "browser-session.dpapi")
	original := []byte("old encrypted snapshot fixture")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(path) // Windows disallows replacement until this handle closes.
	if err != nil {
		t.Fatal(err)
	}
	store, backup, openErr := OpenForRun(path)
	file.Close()
	if openErr == nil || store != nil || backup == "" {
		t.Fatalf("expected failure after backup, got %q %v", backup, openErr)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatal("original was modified")
	}
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, original) {
		t.Fatal("original bytes missing from backup")
	}
	// A retry can reuse the same exact backup, but must preserve any conflict.
	other := []byte("different earlier backup")
	if err = os.WriteFile(backup, other, 0600); err != nil {
		t.Fatal(err)
	}
	if s, _, err := OpenForRun(path); err == nil || s != nil {
		t.Fatal("overwrote a conflicting backup")
	}
	if got, err := os.ReadFile(backup); err != nil || !bytes.Equal(got, other) {
		t.Fatal("conflicting backup was modified")
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatal("original was replaced despite backup conflict")
	}
	if err = os.WriteFile(backup, original, 0600); err != nil {
		t.Fatal(err)
	}
	if s, again, err := OpenForRun(path); err != nil || s == nil || again != backup {
		t.Fatalf("retry did not reuse verified backup: %q %v", again, err)
	}
}

func TestOpenForRunLeavesNewerSchemaAndReadFailuresAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "browser-session.dpapi")
	if s, backup, err := OpenForRun(path); err != nil || s == nil || backup != "" {
		t.Fatalf("missing snapshot: %q %v", backup, err)
	}
	protected, err := securestore.Protect([]byte(`{"version":99,"sessions":"future format"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, protected, 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, dir} {
		s, backup, err := OpenForRun(p)
		if err == nil || s != nil || backup != "" {
			t.Fatalf("unexpected recovery for %s: %q %v", p, backup, err)
		}
		if p == path && !errors.Is(err, errNewerSchema) {
			t.Fatalf("wrong error: %v", err)
		}
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, protected) {
		t.Fatal("newer file was modified")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("unexpected backup created", err)
	}
}

func TestFailedTabWritesPreserveSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tabs")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	tabs := []Tab{{TunnelID: "a", SiteID: "first", URL: "https://one.invalid/"}, {TunnelID: "a", SiteID: "second", URL: "https://two.invalid/"}}
	if err = s.SetTunnelTabs("a", tabs); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() // Deny replacement on Windows.
	for _, edit := range []func() error{func() error { return s.RemoveTab("a", "first", "", tabs[0].URL, false) }, func() error { return s.SetTunnelTabs("a", tabs[1:]) }, func() error { return s.ClearTunnel("a") }, s.MarkClean} {
		if edit() == nil {
			t.Fatal("locked snapshot was changed")
		}
		if !slices.Equal(s.Tabs("a"), tabs) {
			t.Fatal("failed save changed visible tabs")
		}
	}
	reopened, err := Open(path)
	if err != nil || !slices.Equal(reopened.Tabs("a"), tabs) {
		t.Fatal("failed save changed disk", err)
	}
}
