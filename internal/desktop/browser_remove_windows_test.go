//go:build windows

package desktop

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBrowserDeletionProfileChoice(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "profiles.dpapi")
	store, err := profile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := browsersession.Open(filepath.Join(root, "sessions.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store, session: session, browserDataDir: root}
	create := func(id, owner string) string {
		t.Helper()
		if err := store.PutBrowser(route.Browser{ID: id}); err != nil {
			t.Fatal(err)
		}
		folder := filepath.Join(d.browserProfileRoot(id), "mullvad", "persistent")
		if err := os.MkdirAll(folder, 0700); err != nil {
			t.Fatal(err)
		}
		stamp := fmt.Sprintf("%x\n", sha256.Sum256([]byte(owner)))
		if err := os.WriteFile(filepath.Join(folder, ".shanshui-instance"), []byte(stamp), 0600); err != nil {
			t.Fatal(err)
		}
		if err := session.SetTunnelTabs(id, []browsersession.Tab{{URL: "https://example.test/", KeepLogin: true}}); err != nil {
			t.Fatal(err)
		}
		return folder
	}
	a, b := create("a", "a"), create("b", "b")
	foreign := create("wrong", "b")
	if err := d.deleteBrowserConfig("wrong", true); err == nil {
		t.Fatal("accepted mismatched profile")
	}
	if err := d.deleteBrowserConfig("b", false); err != nil {
		t.Fatal(err)
	}
	if err := store.ClearDeletedBrowserSessions(d.clearDeletedBrowser); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(b); err != nil || session.Dirty("b") || !session.Dirty("a") {
		t.Fatal("default removal changed profile data or wrong snapshot")
	}
	locked, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = d.deleteBrowserConfig("a", true)
	locked.Close()
	if err == nil {
		t.Fatal("deleted with a locked configuration")
	}
	if _, err := os.Stat(a); err != nil {
		t.Fatal("failed config write lost original data", err)
	}
	if err := mullvad.StageProfileRemoval(d.browserProfileRoot("a"), "a"); err != nil {
		t.Fatal(err)
	}
	if err := mullvad.ResolveProfileRemoval(d.browserProfileRoot("a"), "a", false); err != nil {
		t.Fatal(err)
	}
	if err := d.deleteBrowserConfig("a", true); err != nil {
		t.Fatal(err)
	}
	reopened, err := profile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if err := reopened.ClearDeletedBrowserSessions(d.clearDeletedBrowser); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(d.browserProfileRoot("a"))
	if err != nil || len(entries) != 0 || session.Dirty("a") {
		t.Fatal("pending removal did not finish", entries, err)
	}
	for _, path := range []string{b, foreign} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal("cross-instance removal", err)
		}
	}
}
