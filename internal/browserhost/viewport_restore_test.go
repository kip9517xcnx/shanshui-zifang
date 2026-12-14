//go:build windows

package browserhost

import (
	"context"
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

// Read the embedded HWND directly, independently of the bounds cached by the host.
// A page can briefly reflow below a responsive breakpoint even if it ends up at
// the right size after the user restores the window.
func TestInteractiveViewportAcrossMinimize(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad component not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><title>Viewport</title><style>
main { display: grid; grid-template-columns: 1fr 1fr }
@media (max-width: 600px) { main { grid-template-columns: 1fr } }
</style><main><span>Left</span><span>Right</span></main>`)
	}))
	defer fixture.Close()
	data := webViewDataDir(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err = host.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	opts := PageOptions{KeepLogin: true, LocalOrigins: []string{fixture.URL}}
	w, err := host.OpenTunnelTab("viewport", "Viewport", "local page", fixture.URL, "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	host.processPendingPresets()
	if err = pumpUntil(func() bool {
		host.processMullvadEvents()
		return w.chromeTitle() == "Viewport" && !w.activeTab().page.isOpeningPreset()
	}, 15*time.Second); err != nil {
		t.Fatalf("fixture did not render: title=%q, error=%v", w.chromeTitle(), err)
	}
	hwnd := w.window.hwnd
	class, _ := windows.UTF16PtrFromString("MozillaWindowClass")
	child, _, _ := user32.NewProc("FindWindowExW").Call(hwnd, 0, uintptr(unsafe.Pointer(class)), 0)
	if child == 0 {
		t.Fatal("embedded window missing")
	}
	settle := func() {
		until := time.Now().Add(250 * time.Millisecond)
		_ = pumpUntil(func() bool { host.processMullvadEvents(); return time.Now().After(until) }, 2*time.Second)
	}
	for _, maximized := range []bool{false, true} {
		if maximized {
			procShowWindow.Call(hwnd, swMaximize)
		}
		settle()
		before := readClientRect(child)
		procShowWindow.Call(hwnd, swMinimize)
		settle()
		if !windowIsMinimized(hwnd) {
			t.Fatal("test window did not minimize")
		}
		hidden := readClientRect(child)
		minParent := readClientRect(hwnd)
		// A pending tab operation can still request content bounds while minimized.
		w.activateTab(w.active)
		afterActivation := readClientRect(child)
		if maximized {
			_, err = host.OpenTunnelWithOptions(w.id, w.name, "local", opts)
			if err != nil {
				t.Fatal(err)
			}
		} else {
			procShowWindow.Call(hwnd, swRestore)
		}
		settle()
		reopened := !windowIsMinimized(hwnd)
		stayedMaximized := windowIsZoomed(hwnd)
		if !reopened {
			procShowWindow.Call(hwnd, swRestore)
		}
		final := readClientRect(child)
		t.Logf("maximized=%t page %dx%d -> %dx%d (minimized host %dx%d) -> %dx%d, reopened=%t", maximized, before.Right, before.Bottom, hidden.Right, hidden.Bottom, minParent.Right, minParent.Bottom, final.Right, final.Bottom, reopened)
		if hidden != before || afterActivation != before || final != before || !reopened || stayedMaximized != maximized {
			t.Errorf("viewport changed or placement lost: before=%+v minimized=%+v background=%+v restored=%+v reopened=%t maximized=%t", before, hidden, afterActivation, final, reopened, stayedMaximized)
		}
	}
}
