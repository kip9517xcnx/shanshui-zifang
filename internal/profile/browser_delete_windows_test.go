//go:build windows

package profile

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBrowserDeletionRetriesOnlyBlockedProfiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range []string{"busy", "free"} {
		if err := s.DeleteBrowser(id); err != nil {
			t.Fatal(err)
		}
	}
	busy := errors.New("busy")
	err = s.ClearDeletedBrowserSessions(func(id string) error {
		if id == "busy" {
			return busy
		}
		return nil
	})
	if !errors.Is(err, busy) || !slices.Equal(s.state.DeletedBrowserSessions, []string{"busy"}) {
		t.Fatal("one failure stalled neighboring profiles", err, s.state.DeletedBrowserSessions)
	}
}

func TestBrowserDeletionAndSessionCleanupSurviveReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles")
	writeLegacyEncrypted(t, path, State{
		Version: schemaVersion, RouteSchema: routeSchemaVersion,
		Browsers:         []route.Browser{{ID: "a"}, {ID: "b"}},
		Sites:            []Site{{ID: "1", TunnelID: "a"}, {ID: "2", BrowserID: "a"}, {ID: "3", BrowserID: "b"}},
		TunnelWindows:    map[string]WindowPlacement{"a": {Width: 800}, "b": {Width: 900}},
		TunnelWhitelists: map[string][]string{"a": {"one.invalid"}, "b": {"two.invalid"}},
	})
	open := func() *Store {
		t.Helper()
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DeleteBrowser("a"); err == nil {
		t.Fatal("locked config was published")
	}
	f.Close()
	for _, v := range []*Store{s, open()} {
		if len(v.Sites()) != 3 || len(v.Browsers()) != 2 || len(v.BrowserWhitelist("a")) != 1 || len(v.state.DeletedBrowserSessions) != 0 {
			t.Fatal("partial deletion")
		}
	}
	if err = s.DeleteBrowser("a"); err != nil {
		t.Fatal(err)
	}
	s = open()
	if len(s.Browsers()) != 1 || s.Browsers()[0].ID != "b" || len(s.Sites()) != 1 || s.Sites()[0].ID != "3" || len(s.BrowserWhitelist("a")) != 0 || len(s.BrowserWhitelist("b")) != 1 {
		t.Fatal("incorrect cascade")
	}
	if _, ok := s.BrowserWindowPlacement("a"); ok {
		t.Fatal("deleted placement survived")
	}
	if v, ok := s.BrowserWindowPlacement("b"); !ok || v.Width != 900 {
		t.Fatal("unrelated placement changed")
	}
	if s.ClearDeletedBrowserSessions(func(string) error { return errors.New("snapshot locked") }) == nil {
		t.Fatal("failed cleanup acknowledged")
	}
	var seen []string
	clean := func(id string) error { seen = append(seen, id); return nil }
	for range 2 {
		if err = open().ClearDeletedBrowserSessions(clean); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []string{"a"}) {
		t.Fatalf("cleaned sessions: %v", seen)
	}
	if err = s.PutBrowser(route.Browser{ID: "a"}); err != nil {
		t.Fatal(err)
	}
	if err = s.ClearDeletedBrowserSessions(clean); err != nil || len(seen) != 1 {
		t.Fatal("recreated browser lost its session", err)
	}
}
