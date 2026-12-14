//go:build windows

package browserhost

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/platform"
)

func TestMullvadNativeViewport(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad runtime not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	useAutomationHarness(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3))
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>Viewport probe</title>
<style>body{margin:0;background:#e8f4ff}button{position:fixed;width:68px;height:36px}
#tl,#tr{top:0}#bl,#br{bottom:0}#tl,#bl{left:0}#tr,#br{right:0}</style>
<button id="tl">TL</button><button id="tr">TR</button><button id="bl">BL</button><button id="br">BR</button>
<script>document.addEventListener('click', event => { event.target.dataset.clicked = event.isTrusted; });</script>`)
	}))
	defer server.Close()
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", "")
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 105*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	host, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := host.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	window, err := host.OpenTunnelTab("viewport", "Viewport test", "probe", server.URL, "local", PageOptions{KeepLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	page := window.activeTab().page
	host.processPendingPresets() // The fixture timeout below measures the document, not a cold kernel launch.
	if err := pumpUntil(func() bool {
		host.processMullvadEvents()
		return strings.Contains(window.activeTab().title, "Viewport probe")
	}, 12*time.Second); err != nil {
		t.Fatal("fixture did not render:", err)
	}
	hwnd := window.window.hwnd
	work, ok := monitorWorkArea(hwnd)
	if !ok {
		t.Fatal("no browser work area")
	}
	resize := func(width, height int32) {
		setWindowPos(hwnd, work.Left, work.Top, window.s(width), window.s(height))
	}

	width, height := window.window.clientSize()
	if width != min(window.s(platform.DefaultWindowWidth), work.Right-work.Left) || height != min(window.s(platform.DefaultWindowHeight), work.Bottom-work.Top) {
		t.Fatalf("fresh browser window has size %dx%d at %d DPI", width, height, window.dpi)
	}
	checkEdges := func() {
		checkMullvadViewport(t, ctx, host, window, page)
		checkMullvadViewportClicks(t, ctx, host, window, page)
	}
	checkEdges()

	t.Log("nonstandard window size")
	resize(1160, 892)
	checkEdges()

	t.Log("maximized window")
	procShowWindow.Call(hwnd, swMaximize)
	checkEdges()

	t.Log("restored window with webpage zoom at 125 percent")
	procShowWindow.Call(hwnd, swRestore)
	resize(837, 653)
	if err := page.remote.session.Chrome(ctx, `window.gBrowser.selectedBrowser.fullZoom = 1.25; return true;`, nil, nil); err != nil {
		t.Fatal(err)
	}
	checkEdges()

	// An existing browser keeps its own last normal bounds and maximized state.
	saved, ok := currentWindowBounds(hwnd)
	if !ok {
		t.Fatal("missing last normal window bounds")
	}
	reopened, err := host.OpenTunnelWithOptions("saved", "Saved browser", "local", PageOptions{Window: &browserprotocol.WindowPlacement{
		X: saved.X, Y: saved.Y, Width: saved.Width, Height: saved.Height, Maximized: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	restored, ok := currentWindowBounds(reopened.window.hwnd)
	saved.Maximized = true
	if !ok || restored != saved {
		t.Fatalf("restored placement %+v, want %+v", restored, saved)
	}
}

func checkMullvadViewport(t *testing.T, ctx context.Context, host *Host, window *TunnelWindow, page *Page) {
	t.Helper()
	var geometry struct {
		Left, Top, Right, Bottom     float64
		StackWidth, StackHeight      float64
		LayoutWidth, LayoutHeight    float64
		Transform                    string
		Scale                        float64
		Zoom                         float64
		Letterboxing, Fingerprinting bool
	}
	var cssSize struct{ Width, Height float64 }
	var lastError error
	matched := pumpUntil(func() bool {
		host.processMullvadEvents()
		lastError = page.remote.session.Chrome(ctx, `
const browser = window.gBrowser.selectedBrowser;
const area = browser.parentElement.getBoundingClientRect();
const view = browser.getBoundingClientRect();
return {
    left: view.left - area.left, top: view.top - area.top,
    right: area.right - view.right, bottom: area.bottom - view.bottom,
    stackWidth: area.width, stackHeight: area.height,
    layoutWidth: browser.clientWidth, layoutHeight: browser.clientHeight,
    scale: window.devicePixelRatio, zoom: browser.fullZoom, transform: window.getComputedStyle(browser).transform,
    letterboxing: Services.prefs.getBoolPref('privacy.resistFingerprinting.letterboxing'),
    fingerprinting: Services.prefs.getBoolPref('privacy.resistFingerprinting'),
};
`, nil, &geometry)
		bounds := window.contentRect()
		fitsHost := math.Abs(geometry.StackWidth*geometry.Scale-float64(bounds.Right-bounds.Left)) <= 2 &&
			math.Abs(geometry.StackHeight*geometry.Scale-float64(bounds.Bottom-bounds.Top)) <= 2
		edgeError := max(math.Abs(geometry.Left), math.Abs(geometry.Top), math.Abs(geometry.Right), math.Abs(geometry.Bottom)) * geometry.Scale
		matchesDPI := math.Abs(geometry.Scale*96-float64(window.dpi)) <= 1
		if lastError != nil || !matchesDPI || !fitsHost || edgeError > 1 || geometry.Transform != "none" {
			return false
		}
		// Page layout and the native resize are delivered asynchronously.
		raw, err := page.remote.session.Execute(ctx, page.remote.context, `({width:window.innerWidth,height:window.innerHeight})`)
		if err != nil {
			lastError = err
			return false
		}
		lastError = json.Unmarshal(raw, &cssSize)
		return lastError == nil && math.Abs(cssSize.Width*geometry.Zoom-geometry.LayoutWidth) <= 2 &&
			math.Abs(cssSize.Height*geometry.Zoom-geometry.LayoutHeight) <= 2
	}, 4*time.Second)
	t.Logf("browser geometry %+v, host viewport %+v", geometry, window.contentRect())
	if matched != nil || lastError != nil {
		t.Fatalf("web content did not fill the native client at monitor DPI: %v (%v)", matched, lastError)
	}
	if geometry.Letterboxing || !geometry.Fingerprinting {
		t.Fatal("expected a full-size viewport with fingerprint resistance enabled")
	}
	t.Logf("page-reported viewport %+v", cssSize)
}

func checkMullvadViewportClicks(t *testing.T, ctx context.Context, host *Host, window *TunnelWindow, page *Page) {
	t.Helper()
	var handle string
	if err := page.remote.session.Chrome(ctx, `return window.docShell.treeOwner.QueryInterface(Ci.nsIBaseWindow).nativeHandle;`, nil, &handle); err != nil {
		t.Fatal(err)
	}
	hwnd, err := strconv.ParseUint(handle, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := page.remote.session.Execute(ctx, page.remote.context, `document.querySelectorAll('button').forEach(button => delete button.dataset.clicked)`); err != nil {
		t.Fatal(err)
	}
	// Post in native client pixels, independently of where Gecko reports the webpage.
	bounds := window.contentRect()
	right, bottom := bounds.Right-bounds.Left-3, bounds.Bottom-bounds.Top-3
	for _, point := range []struct{ x, y int32 }{{2, 2}, {right, 2}, {2, bottom}, {right, bottom}} {
		lParam := uintptr(uint16(point.y))<<16 | uintptr(uint16(point.x))
		procPostMessageW.Call(uintptr(hwnd), wmMouseMove, 0, lParam)
		procPostMessageW.Call(uintptr(hwnd), wmLButtonDown, 1, lParam)
		procPostMessageW.Call(uintptr(hwnd), wmLButtonUp, 0, lParam)
	}
	if err := pumpUntil(func() bool {
		host.processMullvadEvents()
		raw, err := page.remote.session.Execute(ctx, page.remote.context, `['tl','tr','bl','br'].every(id => document.getElementById(id)?.dataset.clicked==='true')`)
		return err == nil && string(raw) == "true"
	}, 4*time.Second); err != nil {
		t.Fatalf("native clicks at the four client edges missed the page buttons: %v", err)
	}
	t.Log("trusted native clicks reached all four webpage corners")
}
