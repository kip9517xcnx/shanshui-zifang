//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"golang.org/x/sys/windows"
)

// Opt-in acceptance on an isolated Windows desktop, with local pages and fresh profiles.
func TestInteractiveMullvadCloseWindow(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" || !isWebViewTestChild() {
		t.Skip("requires the isolated desktop and Mullvad runtime")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/favicon.ico" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Query().Get("read") != "1" {
			http.Redirect(w, r, r.URL.Path+"?read=1#last", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Close fixture</title><body style="background:#345678">Local test page</body>`)
	}))
	defer site.Close()
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	h, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	var lastOpen []browserprotocol.TabSnapshot
	// Production installs the session recorder before the first tab opens.
	h.onTunnelState = func(e TunnelState) {
		if e.Tabs != nil {
			lastOpen = slices.Clone(e.Tabs)
		}
	}
	opts := PageOptions{LocalOrigins: []string{site.URL}, KeepLogin: true}
	w, err := h.OpenTunnelWithOptions("close", "Close test", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string, keep bool) *browserTab {
		t.Helper()
		opts.KeepLogin = keep
		_, err := h.OpenTunnelTab(w.id, w.name, name, site.URL+"/"+name, w.status, opts)
		if err != nil {
			t.Fatal(err)
		}
		h.processPendingPresets()
		tab := w.activeTab()
		if err = pumpUntil(func() bool {
			h.processMullvadEvents()
			return tab.page.remote != nil && !tab.page.isOpeningPreset() && tab.url == site.URL+"/"+name+"?read=1#last"
		}, 20*time.Second); err != nil {
			t.Fatalf("%s did not load: url=%q title=%q preset=%t remote=%t failure=%+v wait=%v", name, tab.url, tab.title, tab.page.isOpeningPreset(), tab.page.remote != nil, tab.page.failure, err)
		}
		return tab
	}
	a, b := open("alpha", true), open("beta", true)
	open("removed", true)
	w.CloseActiveTab()
	h.UpdateTunnelStatus(w.id, "retrying")
	c := open("private", false)
	if top, _, _ := user32.NewProc("GetTopWindow").Call(w.window.hwnd); top != w.noticeOverlay || !windowIsVisible(w.noticeOverlay) {
		t.Fatal("newly attached page covered the active reconnect notice")
	}
	h.UpdateTunnelStatus(w.id, "local")
	if a.page.remote.session != b.page.remote.session || a.page.remote.session == c.page.remote.session {
		t.Fatal("fixture did not create shared and independent kernels")
	}
	if !w.sessionRecorded || len(lastOpen) != 3 {
		t.Fatalf("fixture did not record open tabs: %+v", lastOpen)
	}
	// Hold wait-only handles for our own embedded browsers. Socket closure alone does not prove process exit.
	hwnd := w.window.hwnd
	class := windows.StringToUTF16Ptr("MozillaWindowClass")
	pids := map[uint32]windows.Handle{}
	for child := uintptr(0); ; {
		child, _, _ = user32.NewProc("FindWindowExW").Call(hwnd, child, uintptr(unsafe.Pointer(class)), 0)
		if child == 0 {
			break
		}
		var pid uint32
		user32.NewProc("GetWindowThreadProcessId").Call(child, uintptr(unsafe.Pointer(&pid)))
		if _, ok := pids[pid]; ok {
			continue
		}
		handle, e := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
		if e != nil {
			t.Fatal(e)
		}
		pids[pid] = handle
		defer windows.CloseHandle(handle)
	}
	if len(pids) != 2 {
		t.Fatalf("found %d embedded browser processes", len(pids))
	}
	const sampleTimer = 0x5971
	var cover uintptr
	var snapshot []browserprotocol.TabSnapshot
	frames, changes, completions := 0, 0, 0
	var last []uint32
	sample := func() {
		top, _, _ := user32.NewProc("GetTopWindow").Call(hwnd)
		if top != cover || !windowIsVisible(cover) || readClientRect(hwnd) != readClientRect(cover) {
			t.Error("old surface exposed during close")
		}
		if frames > 0 && !slices.Equal(last, w.progressPixels) {
			changes++
		}
		frames++
		last = append(last[:0], w.progressPixels...)
	}
	previous := w.window.onMessage
	w.window.onMessage = func(m, wp, lp uintptr) bool {
		if m == wmTimer && wp == sampleTimer && w.closing.hwnd != 0 {
			sample()
			return true
		}
		return previous(m, wp, lp)
	}
	w.onEvent = func(e TunnelState) {
		if e.TabClosed {
			t.Error("whole-window exit reported a manual tab close")
		}
		if e.Tabs != nil {
			if snapshot != nil {
				t.Error("duplicate final snapshot")
			}
			snapshot = slices.Clone(e.Tabs)
			cover = w.closing.hwnd
			sample()
			procSetTimer.Call(hwnd, sampleTimer, 48, 0)
			procPostMessageW.Call(hwnd, wmClose, 0, 0)
		}
		if e.Closed {
			completions++
		}
	}
	start := time.Now()
	w.performWindowButton(windowButtonClose)
	if err = pumpUntil(func() bool { return w.window == nil }, 24*time.Second); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)
	if completions != 1 || lookupOverlay(cover) != nil || len(h.mullvadPages) != 0 || len(h.mullvadSessions) != 0 {
		t.Fatal("close left a window, tab context or session behind")
	}
	for _, handle := range pids {
		signalled, e := windows.WaitForSingleObject(handle, 0)
		if e != nil || signalled != windows.WAIT_OBJECT_0 {
			t.Fatal("Mullvad still running after window close")
		}
	}
	expected := []browserprotocol.TabSnapshot{{Name: "alpha", URL: site.URL + "/alpha?read=1#last", KeepLogin: true}, {Name: "beta", URL: site.URL + "/beta?read=1#last", KeepLogin: true}, {Name: "private", URL: site.URL + "/private?read=1#last"}}
	if !slices.Equal(snapshot, expected) {
		t.Fatalf("restorable snapshot = %+v, want %+v", snapshot, expected)
	}
	t.Logf("closed three tabs in two kernels: %s; sampled %d covered frames (%d moving)", elapsed, frames, changes)
	reopened, err := h.OpenTunnelWithOptions("close", "Close test", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	var restore []browserprotocol.RestoreTab
	for _, tab := range snapshot {
		restore = append(restore, browserprotocol.RestoreTab{TabSnapshot: tab})
	}
	if err = reopened.restoreSessionTabs(restore); err != nil {
		t.Fatal(err)
	}
	if err = pumpUntil(func() bool {
		h.processMullvadEvents()
		if len(reopened.tabs) != len(expected)+1 {
			return false
		}
		for i, s := range expected {
			tab := reopened.tabs[i+1]
			if tab.name != s.Name || tab.url != s.URL || tab.page.keepLogin != s.KeepLogin || tab.page.remote == nil {
				return false
			}
		}
		return true
	}, 20*time.Second); err != nil {
		t.Fatal("saved tabs did not reopen correctly")
	}
}

func TestInteractiveMullvadCloseDuringStartup(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" || !isWebViewTestChild() {
		t.Skip("requires the isolated desktop and Mullvad runtime")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	data := webViewDataDir(t)
	h, err := startHost(t.Context(), data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	h.onTunnelState = func(e TunnelState) {
		if e.Tabs != nil {
			t.Error("closing a connecting browser overwrote its restore snapshot")
		}
	}
	w, err := h.OpenTunnelWithOptions("warm", "Warm close", "connecting", PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.prepareMullvadStartup("fixture", true)
	l := w.mullvadStartup
	if l == nil {
		t.Fatal("no pending kernel")
	}
	// The process is actually using our disposable profile, not just hashing its runtime.
	name, err := windows.UTF16PtrFromString(filepath.Join(h.mullvadDataDir, "persistent", "parent.lock"))
	if err != nil {
		t.Fatal(err)
	}
	locked := func() bool {
		f, e := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if e == nil {
			windows.CloseHandle(f)
		}
		return e == windows.ERROR_SHARING_VIOLATION
	}
	if err = pumpUntil(locked, 34*time.Second); err != nil {
		t.Fatal("fixture never locked its profile")
	}
	hwnd := w.window.hwnd
	w.performWindowButton(windowButtonClose)
	if err = pumpUntil(func() bool { return w.window == nil }, 24*time.Second); err != nil {
		t.Fatal(err)
	}
	select {
	case <-l.done:
	default:
		t.Fatal("window destroyed before startup cancellation completed")
	}
	if lookupNativeWindow(hwnd) != nil || len(h.mullvadSessions) != 0 || locked() {
		t.Fatal("closing during startup left a window, session or profile lock behind")
	}
}
