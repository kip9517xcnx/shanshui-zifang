package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBookmarkURLKey(t *testing.T) {
	for _, pair := range [][2]string{
		{" HTTPS://Example.test:00443 ", "https://example.test/"},
		{"HTTP://[2001:DB8::1]:80", "http://[2001:db8::1]/"},
		{"https://[2001:DB8::1]:8443", "https://[2001:db8::1]:8443/"},
		{"http://[fe80::1%25ScopeA]", "http://[fe80::1%25ScopeA]/"},
		{"https://example.test/aa%2fbb?A=x%2By#Frag%2F", "https://example.test/aa%2fbb?A=x%2By#Frag%2F"},
		{"https://example.test?", "https://example.test/?"},
		{"https://example.test#", "https://example.test/#"},
		{"https://example.test:65536", ""}, {"relative/path", ""}, {"about:blank", ""}, {"http://::1", ""},
	} {
		if got := BookmarkURLKey(pair[0]); got != pair[1] {
			t.Errorf("BookmarkURLKey(%q) = %q, want %q", pair[0], got, pair[1])
		}
	}
}

func TestImportBookmarksMergeAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, browser := range []route.Browser{{ID: "one", RouteID: "route", LegacyTunnelID: "one"}, {ID: "two", RouteID: "route"}} {
		if err := s.PutBrowser(browser); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutSettings(Settings{DefaultKeepLoginSet: true, DefaultKeepLogin: false}); err != nil {
		t.Fatal(err)
	}
	original := Site{ID: "existing", Name: "original", TunnelID: "one", URL: "https://Example.test:443", LoginMode: "persist", AllowedPermissions: []string{"camera"}}
	if err := s.PutSite(original); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSite(Site{ID: "other", Name: "elsewhere", BrowserID: "two", URL: "https://example.test/path"}); err != nil {
		t.Fatal(err)
	}
	rows := []Site{
		{ID: "existing", Name: "renamed", URL: "https://example.test/"},
		{Name: " New ", URL: " https://example.test/path ", BrowserID: "two", TunnelID: "other", LoginMode: "persist", KeepLogin: true, AllowedPermissions: []string{"camera"}, AllowWebRTC: true, AllowHosts: []string{"elsewhere.test"}},
		{Name: "duplicate in file", URL: "https://EXAMPLE.test:443/path"},
		{Name: "section", URL: "https://example.test/path#section"},
	}
	if n, u, d, err := s.ImportBookmarks("one", rows); err != nil || n != 2 || u != 1 || d != 1 {
		t.Fatalf("import = %d, %d, %d, %v", n, u, d, err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if n, u, d, err := s.ImportBookmarks("one", rows); err != nil || n != 0 || u != 0 || d != 4 {
		t.Fatalf("repeat = %d, %d, %d, %v", n, u, d, err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("duplicate-only import rewrote the store")
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	sites := reopened.Sites()
	if len(sites) != 4 || !strings.HasPrefix(sites[2].ID, "site-") || sites[2].ID == sites[3].ID {
		t.Fatalf("expected two newly assigned sites: %+v", sites)
	}
	original.Name = "renamed"
	want := Site{ID: sites[2].ID, Name: "New", BrowserID: "one", TunnelID: "one", URL: "https://example.test/path", LoginMode: "inherit", KeepLogin: false}
	if !reflect.DeepEqual(sites[0], original) || !reflect.DeepEqual(sites[2], want) {
		t.Fatalf("saved sites = %+v", sites)
	}
}

func TestImportBookmarksAtomicValidation(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutBrowser(route.Browser{ID: "only-local"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutSite(Site{ID: "elsewhere", BrowserID: "another", Name: "unrelated", URL: "https://example.test"}); err != nil {
		t.Fatal(err)
	}
	first := Site{Name: "local", URL: "http://[::1]:8000/a"}
	before, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	for _, last := range []Site{
		{Name: "external", URL: "https://example.test"},
		{Name: "invalid", URL: "file:///x"},
		{Name: "", URL: "http://localhost:9000"},
	} {
		if n, u, d, err := s.ImportBookmarks("only-local", []Site{first, last}); err == nil || n != 0 || u != 0 || d != 0 {
			t.Fatalf("bad batch accepted: %+v", last)
		}
	}
	if _, _, _, err := s.ImportBookmarks("deleted", []Site{first}); err == nil {
		t.Fatal("missing browser accepted")
	}
	after, err := os.ReadFile(s.path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) || len(s.Sites()) != 1 {
		t.Fatal("rejected batch changed config")
	}
	if n, _, _, err := s.ImportBookmarks("only-local", []Site{first}); err != nil || n != 1 || !s.Sites()[1].KeepLogin {
		t.Fatalf("default-policy local bookmark import failed: %v", err)
	}
}

func TestImportBookmarksConcurrent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutBrowser(route.Browser{ID: "local"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			_, _, _, err := s.ImportBookmarks("local", []Site{{Name: "same address", URL: "http://127.0.0.1:9022/"}})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := len(s.Sites()); n != 1 {
		t.Fatalf("concurrent imports produced %d records", n)
	}
}

func TestImportBookmarksSkipsChangedAndAmbiguousTargets(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutBrowser(route.Browser{ID: "target", RouteID: "route"}); err != nil {
		t.Fatal(err)
	}
	for _, item := range []Site{
		{ID: "one", BrowserID: "target", Name: "same one", URL: "https://example.test"},
		{ID: "two", BrowserID: "target", Name: "same two", URL: "https://example.test:443/"},
		{ID: "moved", BrowserID: "target", Name: "new address", URL: "https://example.test/new"},
		{ID: "unrelated", BrowserID: "sibling", Name: "sibling", URL: "https://sibling.test"},
		{ID: "after-preview", BrowserID: "target", Name: "added later", URL: "https://example.test/concurrent"},
	} {
		if err := s.PutSite(item); err != nil {
			t.Fatal(err)
		}
	}
	before := s.Sites()
	attempts := []Site{
		{ID: "one", Name: "ambiguous", URL: "https://EXAMPLE.test/"},
		{ID: "moved", Name: "stale address", URL: "https://example.test/old"},
		{ID: "unrelated", Name: "wrong browser", URL: "https://sibling.test"},
		{ID: "deleted", Name: "removed since preview", URL: "https://example.test/gone"},
		{Name: "new duplicate", URL: "https://example.test/concurrent"},
	}
	if n, u, d, err := s.ImportBookmarks("target", attempts); err != nil || n != 0 || u != 0 || d != len(attempts) {
		t.Fatalf("conflicts result = %d %d %d %v", n, u, d, err)
	}
	if !reflect.DeepEqual(before, s.Sites()) {
		t.Fatal("one of the stale updates changed a record")
	}
}

func TestImportBookmarksFailedWriteKeepsRenamesAndAdditionsAtomic(t *testing.T) {
	root := t.TempDir()
	s, err := Open(filepath.Join(root, "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.PutBrowser(route.Browser{ID: "target", RouteID: "route"}); err != nil {
		t.Fatal(err)
	}
	before := Site{ID: "one", BrowserID: "target", Name: "original", URL: "https://example.test"}
	if err := s.PutSite(before); err != nil {
		t.Fatal(err)
	}
	// A file cannot serve as the parent directory of the next atomic write.
	s.path = filepath.Join(s.path, "child")
	rows := []Site{{ID: "one", Name: "renamed", URL: "https://example.test"}, {Name: "new", URL: "https://new.test"}}
	if n, u, d, err := s.ImportBookmarks("target", rows); err == nil || n != 0 || u != 0 || d != 0 {
		t.Fatalf("failed write returned %d %d %d %v", n, u, d, err)
	}
	if got := s.Sites(); !reflect.DeepEqual(got, []Site{before}) {
		t.Fatalf("failed write changed memory: %+v", got)
	}
}
