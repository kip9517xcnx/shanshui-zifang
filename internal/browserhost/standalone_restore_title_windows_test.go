//go:build windows

package browserhost

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

// Restore a tab whose preset name identifies an earlier site. Check the
// actual Gecko tab button both before any document arrives and after a redirect.
func TestStandaloneGeckoRestoreTitle(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	started := make(chan struct{}, 1)
	response := make(chan struct{})
	final := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/empty" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path != "/lookup" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><title>IP 地址查询</title><p>Fixture</p>")
	}))
	defer final.Close()
	entry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-response:
			http.Redirect(w, r, final.URL+"/lookup", http.StatusFound)
		case <-r.Context().Done():
		}
	}))
	defer entry.Close()
	b := standaloneBrowser{id: "restored-title-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", Status: "local", LocalOrigins: []string{entry.URL, final.URL}}); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	row := browserprotocol.RestoreTab{TabSnapshot: browserprotocol.TabSnapshot{SiteID: "source-site", Name: "google.example", URL: entry.URL + "/saved", KeepLogin: true}, PermissionOrigin: entry.URL}
	if err := b.restore([]browserprotocol.RestoreTab{row}); err != nil {
		t.Fatal(err)
	}
	wait := func(label string, done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 15*time.Second); err != nil {
			t.Fatalf("%s: %v (active=%+v)", label, err, b.active)
		}
	}
	wait("request stored destination", func() bool {
		select {
		case <-started:
			return true
		default:
			return false
		}
	})
	u, _ := url.Parse(entry.URL)
	geckoControlCenters(t, hwnd, u.Host)
	if got, want := geckoVisibleAddress(t, hwnd), entry.URL+"/saved"; got != want {
		t.Fatalf("restored loading address = %q, want %q", got, want)
	}
	frameScreenshot(t, hwnd, "restored-tab-loading")
	close(response)
	wait("receive redirected document", func() bool {
		return b.active.url == final.URL+"/lookup" && b.active.title == "IP 地址查询" && !b.active.loading
	})
	geckoControlCenters(t, hwnd, "IP 地址查询")
	if got, want := geckoVisibleAddress(t, hwnd), final.URL+"/lookup"; got != want {
		t.Fatalf("restored redirected address = %q, want %q", got, want)
	}
	if b.active.siteID != "source-site" || b.active.name != "google.example" {
		t.Fatal("restored tab lost its preset identity")
	}
	emptyURL := final.URL + "/empty"
	if err := b.navigate(b.active, emptyURL); err != nil {
		t.Fatal(err)
	}
	wait("204 keeps the current document", func() bool {
		return !b.active.loading && b.active.url == final.URL+"/lookup" && b.active.title == "IP 地址查询" && b.active.panel.Kind == ""
	})
	if err := b.openTab("Empty response", emptyURL, PageOptions{KeepLogin: true}, false); err != nil {
		t.Fatal(err)
	}
	wait("204 finishes the initial blank tab", func() bool {
		return !b.active.loading && b.active.url == "" && b.active.panel.Kind == "no-content"
	})
	geckoControlCenters(t, hwnd, "此次请求未打开新网页")
}

// An obsolete preset can fail before a browser tab exists. Exercise the real
// Home retry and verify the saved destination survives the invalid preset.
func TestStandaloneGeckoRestoreRetry(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><title>恢复成功</title>`)
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "restore-retry-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "恢复验收", Status: "local", LocalOrigins: []string{fixture.URL}}); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	setWindowPos(hwnd, 50, 50, 960, 700)
	url := fixture.URL + "/saved?record=42#section"
	rows := []browserprotocol.RestoreTab{
		{TabSnapshot: browserprotocol.TabSnapshot{Name: "失效的预设", SiteID: "deleted", URL: url, KeepLogin: true}, PermissionOrigin: "invalid", Permissions: []string{"camera"}},
		{TabSnapshot: browserprotocol.TabSnapshot{Name: "普通标签", URL: fixture.URL + "/other", KeepLogin: true}},
	}
	if err := b.restore(rows); err != nil {
		t.Fatal(err)
	}
	wait := func(done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 15*time.Second); err != nil {
			t.Fatalf("waiting for recovery UI: %v, tabs=%d failures=%d", err, len(b.tabs), len(b.failedRestore))
		}
	}
	wait(func() bool { return len(b.failedRestore) == 1 && b.active.url == rows[1].URL && !b.active.loading })
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "1 个标签未恢复，前往主页")[0])
	wait(func() bool { return b.active.home })
	retry := geckoControlCenters(t, hwnd, "重试")[0]
	frameScreenshot(t, hwnd, "restore-failure")
	clickGeckoControl(t, hwnd, retry)
	wait(func() bool { return len(b.failedRestore) == 0 && b.active.url == url && !b.active.loading })
	if len(b.tabs) != 3 || b.active.allowed["camera"] || b.active.webRTC {
		t.Fatal("retry duplicated a tab or kept a stale grant")
	}
}
