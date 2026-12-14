//go:build windows

package browserhost

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The manager uses tunnel-open to switch windows and tunnel-open-tab to
// launch sites in an existing browser. Both commands should reveal the target
// window, even when Gecko reuses the currently selected profile and tab.
func TestStandaloneGeckoManagerActivation(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><title>%s</title><input autofocus>`, r.URL.Path)
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "activation", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	launch := func(path string) {
		t.Helper()
		c := controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "Activation", Theme: "light", Status: "local", KeepLogin: true, LocalOrigins: []string{fixture.URL}}
		if path != "" {
			c.Cmd = "tunnel-open-tab"
			c.Site = path
			c.URL = fixture.URL + path
		}
		if _, err := b.command(c); err != nil {
			t.Fatal(path, err)
		}
	}
	launch("")
	hwnd := b.active.profile.session.WindowHandle()
	wait := func(label string, ready func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return ready()
		}, 8*time.Second); err != nil {
			t.Fatalf("%s: %v (visible=%v minimized=%v tabs=%d)", label, err, windowIsVisible(hwnd), windowIsMinimized(hwnd), len(b.tabs))
		}
	}
	minimize := func() {
		t.Helper()
		procPostMessageW.Call(hwnd, 0x0112, 0xf020, 0) // WM_SYSCOMMAND, SC_MINIMIZE
		wait("minimize", func() bool { return windowIsMinimized(hwnd) })
	}
	thread, err := windows.GetWindowThreadProcessId(windows.HWND(hwnd), nil)
	if err != nil {
		t.Fatal(err)
	}
	shown := func() bool {
		var info windows.GUIThreadInfo
		info.Size = uint32(unsafe.Sizeof(info))
		if err := windows.GetGUIThreadInfo(thread, &info); err != nil {
			t.Fatal(err)
		}
		return windowIsVisible(hwnd) && !windowIsMinimized(hwnd) && uintptr(info.Active) == hwnd && uintptr(info.Focus) == hwnd
	}
	minimize()
	launch("")
	wait("switch to existing window", shown)
	if len(b.tabs) != 1 || !b.active.home {
		t.Fatal("switching windows changed tabs")
	}
	for i, path := range []string{"/one", "/two", "/one", "/one"} {
		minimize()
		launch(path)
		wait("open "+path, func() bool { return shown() && b.active.title == path && !b.active.loading })
		if b.active.profile.session.WindowHandle() != hwnd || len(b.tabs) != min(i+2, 3) {
			t.Fatalf("unexpected profile or duplicated tab after %s", path)
		}
	}
	minimize()
	if _, err := b.command(controlCommand{Cmd: "tunnel-theme", Identity: b.id, Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if !windowIsMinimized(hwnd) {
		t.Fatal("background updates must not activate a window")
	}
}
