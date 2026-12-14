//go:build windows

package browserhost

import (
	"image"
	"image/color"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"testing"
	"time"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

// The document reports its own protected dimensions through loopback HTTP.
// Compare those dimensions with the actual painted page as the native window
// maximizes and restores, without enabling a browser automation endpoint.
func TestStandaloneGeckoProtectedViewportResize(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// Only assert authored chrome colors and corner styles when Windows is
	// not requesting its own high-contrast palette. Keep testing geometry.
	var contrast struct {
		size, flags uint32
		scheme      uintptr
	}
	contrast.size = uint32(unsafe.Sizeof(contrast))
	if ok, _, err := user32.NewProc("SystemParametersInfoW").Call(0x42 /* SPI_GETHIGHCONTRAST */, uintptr(contrast.size), uintptr(unsafe.Pointer(&contrast)), 0); ok == 0 {
		t.Fatal("read Windows contrast settings", err)
	}
	standardColors := contrast.flags&1 == 0 // HCF_HIGHCONTRASTON
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	type viewport struct {
		Width, Height int
		Zone, Prior   string
	}
	reports := make(chan viewport, 32)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/report" {
			width, widthErr := strconv.Atoi(r.URL.Query().Get("width"))
			height, heightErr := strconv.Atoi(r.URL.Query().Get("height"))
			if widthErr != nil || heightErr != nil {
				http.Error(w, "invalid viewport dimensions", http.StatusBadRequest)
				return
			}
			select {
			case reports <- viewport{Width: width, Height: height, Zone: r.URL.Query().Get("zone"), Prior: r.URL.Query().Get("prior")}:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><title>Protected viewport fixture</title>
<style>html,body{margin:0;width:100%;height:100%;overflow:hidden;forced-color-adjust:none;background:rgb(39,225,184)}</style>
<script>
const prior = localStorage.getItem('viewport-marker') || '';
localStorage.setItem('viewport-marker', 'first-run');
const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
function report() {
  fetch('/report?' + new URLSearchParams({width: innerWidth, height: innerHeight, zone, prior})).catch(() => {});
}
addEventListener('load', report);
addEventListener('resize', report);
setInterval(report, 200);
</script>`)
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "protected-viewport-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "视口测试", Status: "local", Theme: "light", LocalOrigins: []string{fixture.URL}}); err != nil {
		t.Fatal(err)
	}
	if err := b.openTab("Protected viewport fixture", fixture.URL, PageOptions{KeepLogin: true}, false); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	scale := float64(dpi) / 96
	px := func(n int32) int32 { return n * int32(dpi) / 96 }
	work, ok := monitorWorkArea(hwnd)
	if !ok {
		t.Fatal("no browser monitor work area")
	}
	width := min(px(900), work.Right-work.Left-px(150))
	height := min(px(600), work.Bottom-work.Top-px(150))
	if width < px(500) || height < px(400) {
		t.Skip("requires a monitor large enough to exercise two viewport size buckets")
	}
	setWindowPos(hwnd, work.Left+px(30), work.Top+px(30), width, height)

	// These are the pinned runtime's default RFP stepping intervals.
	step := func(dimension int, width bool) int {
		if dimension <= 500 {
			return 50
		}
		if dimension <= 1600 && !width {
			return 100
		}
		return 200
	}
	pagePixel := func(img *image.NRGBA, x, y int) bool {
		c := img.NRGBAAt(x, y)
		return c.R == 39 && c.G == 225 && c.B == 184
	}
	paintedArea := func(img *image.NRGBA) image.Rectangle {
		area := image.Rectangle{Min: img.Bounds().Max}
		for y := 0; y < img.Bounds().Max.Y; y++ {
			for x := 0; x < img.Bounds().Max.X; x++ {
				if pagePixel(img, x, y) {
					area.Min.X, area.Min.Y = min(area.Min.X, x), min(area.Min.Y, y)
					area.Max.X, area.Max.Y = max(area.Max.X, x+1), max(area.Max.Y, y+1)
				}
			}
		}
		return area
	}
	capture := func() *image.NRGBA {
		return captureWindow(t, &TunnelWindow{window: &nativeWindow{hwnd: hwnd}}, func(dc uintptr) {
			if ok, _, err := user32.NewProc("PrintWindow").Call(hwnd, dc, 3); ok == 0 {
				t.Fatal("capture viewport", err)
			}
		})
	}
	waitViewport := func(label string, accept func(viewport) bool) viewport {
		t.Helper()
		var current viewport
		var area image.Rectangle
		var img *image.NRGBA
		var nextCapture time.Time
		err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			for len(reports) > 0 {
				current = <-reports
			}
			if current.Width <= 0 || current.Height <= 0 || !accept(current) || time.Now().Before(nextCapture) {
				return false
			}
			nextCapture = time.Now().Add(150 * time.Millisecond)
			img = capture()
			area = paintedArea(img)
			// Wait for the chosen chrome theme to paint before capturing the page.
			if standardColors && b.theme == "dark" && img.NRGBAAt(img.Bounds().Dx()/2, img.Bounds().Dy()-int(px(5))) != (color.NRGBA{A: 255}) {
				return false
			}
			return !area.Empty() && math.Abs(float64(area.Dx())-float64(current.Width)*scale) <= 2 &&
				math.Abs(float64(area.Dy())-float64(current.Height)*scale) <= 2
		}, 15*time.Second)
		if err != nil {
			frameScreenshot(t, hwnd, "protected-viewport-"+label+"-failed")
			target, reason := b.engine.LastBlocked()
			t.Fatalf("%s viewport report %+v, painted area %v, active=%+v, blocked=%d, lastTarget=%q, lastReason=%q: %v",
				label, current, area, b.active, b.engine.BlockedCount(), target, reason, err)
		}
		client := readClientRect(hwnd)
		home := geckoControlCenters(t, hwnd, "主页")[0]
		procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&home)))
		// The Home button marks the center of the 40px tab strip. The 40px
		// navigation row and the 24px bottom status bar bound the letterbox.
		contentTop := int(home.Y + px(60))
		contentBottom := int(client.Bottom - px(24))
		left, right := area.Min.X, int(client.Right)-area.Max.X
		top, bottom := area.Min.Y-contentTop, contentBottom-area.Max.Y
		if math.Abs(float64(left-right))/scale > 3 || math.Abs(float64(top-bottom))/scale > 3 {
			t.Fatalf("%s page is off center: left/right=%d/%d top/bottom=%d/%d", label, left, right, top, bottom)
		}
		availableWidth := float64(client.Right) / scale
		availableHeight := float64(contentBottom-contentTop) / scale
		for _, dimension := range []struct {
			name      string
			size      int
			available float64
			width     bool
		}{{"width", current.Width, availableWidth, true}, {"height", current.Height, availableHeight, false}} {
			unused := dimension.available - float64(dimension.size)
			if dimension.size%step(dimension.size, dimension.width) != 0 || unused < -2 || unused > float64(step(int(dimension.available), dimension.width))+2 {
				t.Fatalf("%s protected %s %d does not use the available %.1fpx bucket", label, dimension.name, dimension.size, dimension.available)
			}
		}
		// Gecko draws rounded corners only when there is room for its native
		// outline. Avoid depending on the exact threshold in packed windows.
		if standardColors && max(left+right, top+bottom) >= int(px(24)) {
			for _, corner := range []image.Point{area.Min, {X: area.Max.X - 1, Y: area.Min.Y}, {X: area.Min.X, Y: area.Max.Y - 1}, area.Max.Sub(image.Pt(1, 1))} {
				if pagePixel(img, corner.X, corner.Y) {
					t.Fatalf("%s native letterbox corner is square at %v", label, corner)
				}
			}
		}
		// On a wide gutter the native shadow darkens the pixels just outside
		// the outline compared with the undisturbed background farther away.
		if standardColors && left >= int(px(28)) {
			y := area.Min.Y + area.Dy()/2
			near := img.NRGBAAt(area.Min.X-int(px(3)), y)
			far := img.NRGBAAt(area.Min.X-int(px(25)), y)
			if near == far {
				t.Fatalf("%s native letterbox shadow missing: near=%v far=%v", label, near, far)
			}
		}
		frameScreenshot(t, hwnd, "protected-viewport-"+label)
		t.Logf("%s protected viewport %+v, painted area %v, margins L/R/T/B=%d/%d/%d/%d, DPI %d", label, current, area, left, right, top, bottom, dpi)
		return current
	}
	normal := waitViewport("normal", func(viewport) bool { return true })
	procShowWindow.Call(hwnd, swMaximize)
	maximized := waitViewport("maximized", func(size viewport) bool {
		return windowIsZoomed(hwnd) && size.Width >= normal.Width && size.Height >= normal.Height &&
			(size.Width > normal.Width || size.Height > normal.Height)
	})
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-theme", Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	waitViewport("maximized-dark", func(size viewport) bool { return size == maximized })
	page := b.active
	if err := b.selectTab(b.tabs[0]); err != nil {
		t.Fatal(err)
	}
	geckoControlCenters(t, hwnd, "预设标签")
	// Check both sides of the mast against the centered 1000 CSS px column
	// and its responsive 18–38px padding. The outer dark canvas stays exposed.
	if standardColors {
		if err := pumpUntil(func() bool {
			img := capture()
			width := img.Bounds().Dx()
			padding := min(38.0, max(18.0, float64(width)/scale*0.035))
			inset := (width-min(width, int(px(1000))))/2 + int(math.Round(padding*scale))
			delta := int(px(12))
			y := int(px(156))
			black := color.NRGBA{A: 255}
			return img.NRGBAAt(inset-delta, y) == black && img.NRGBAAt(width-inset+delta, y) == black &&
				img.NRGBAAt(inset+delta, y) != black && img.NRGBAAt(width-inset-delta, y) != black
		}, 5*time.Second); err != nil {
			frameScreenshot(t, hwnd, "home-maximized-failed")
			t.Fatal("maximized Home did not paint its mast inside the centered column", err)
		}
	}
	frameScreenshot(t, hwnd, "home-maximized")
	if err := b.selectTab(page); err != nil {
		t.Fatal(err)
	}
	procShowWindow.Call(hwnd, swRestore)
	restored := waitViewport("restored", func(size viewport) bool {
		return !windowIsZoomed(hwnd) && size == normal
	})
	t.Logf("normal %+v -> maximized %+v -> restored %+v", normal, maximized, restored)

	// Reopen the same persistent profile and restore this origin with a custom
	// time zone. Verify the website still sees its storage and its chosen zone,
	// while observing exactly the default profile's maximized viewport bucket.
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-close"}); err != nil {
		t.Fatal(err)
	}
	const zone = "Asia/Shanghai"
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "视口测试", Status: "local", Theme: "light", TimeZone: zone, LocalOrigins: []string{fixture.URL}}); err != nil {
		t.Fatal(err)
	}
	hwnd = b.active.profile.session.WindowHandle()
	row := browserprotocol.RestoreTab{TabSnapshot: browserprotocol.TabSnapshot{Name: "Protected viewport fixture", URL: fixture.URL, KeepLogin: true}}
	if err := b.restore([]browserprotocol.RestoreTab{row}); err != nil {
		t.Fatal(err)
	}
	procShowWindow.Call(hwnd, swMaximize)
	reopened := waitViewport("reopened-timezone", func(size viewport) bool {
		return windowIsZoomed(hwnd) && size.Zone == zone && size.Prior == "first-run"
	})
	if reopened.Width != maximized.Width || reopened.Height != maximized.Height {
		t.Fatalf("reopened %s profile viewport %+v, expected %dx%d", zone, reopened, maximized.Width, maximized.Height)
	}
}
