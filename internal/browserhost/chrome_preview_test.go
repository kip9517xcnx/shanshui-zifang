//go:build windows

package browserhost

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

var procGdiFlush = gdi32.NewProc("GdiFlush")

func TestChromePreview(t *testing.T) {
	if os.Getenv("SHANSHUI_CHROME_PREVIEW") == "" {
		t.Skip("set SHANSHUI_CHROME_PREVIEW=1 to render preview images")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	host := &Host{visible: false, tunnelWindows: map[string]*TunnelWindow{}}
	host.blocked = 3
	window, err := createChromeWindow("山水 · 测试隧道", false)
	if err != nil {
		t.Fatal(err)
	}
	defer window.destroy()
	w := &TunnelWindow{
		host: host, id: "t1", name: "测试隧道", status: "connected", window: window,
		active: 1, dpi: 96, dark: false, hoverTab: 3, hoverClose: 3, hoverScroll: -1, tabScroll: 0,
	}
	w.tabs = []*browserTab{
		{id: "home", name: "起始页", home: true},
		{id: "tab-1", name: "内部系统 · 管理后台", url: "http://127.0.0.1:19080/", state: PageState{CanGoBack: true}},
		{id: "tab-2", name: "资料库 · wiki.internal", url: "https://wiki.internal/"},
		{id: "tab-3", name: "新标签 · www.baidu.com", url: "https://www.baidu.com/"},
	}
	w.tabs[1].title = "内部系统 · 管理后台 · 长标题随标签宽度渐隐"
	w.tabs[2].title = "资料库 · wiki.internal · 项目文档与历史归档"
	w.tabs[1].favicon = createFaviconIcon(colorImage(0, 103, 192))
	w.tabs[2].favicon = createFaviconIcon(colorImage(16, 124, 16))
	defer destroyTaskbarIcon(w.tabs[1].favicon)
	defer destroyTaskbarIcon(w.tabs[2].favicon)
	host.tunnelWindows["t1"] = w
	window.onSize = func(width, height int32) { w.layout() }
	window.onMessage = func(message, wparam, lparam uintptr) bool {
		return w.handleChromeMessage(message, wparam, lparam)
	}
	window.onMessageResult = func(message, wparam, lparam uintptr) (uintptr, bool) {
		if message == wmNCHitTest {
			return w.hitTest(lparam), true
		}
		return 0, false
	}
	refreshWindowFrame(window.hwnd)
	w.layout()
	showChromeWindow(window.hwnd, false, false)

	if err := os.MkdirAll("../../.cache/chrome-preview", 0755); err != nil {
		t.Fatal(err)
	}

	type variant struct {
		name        string
		dark        bool
		dpi         uint32
		width       int32
		tabs        int
		status      string
		loading     bool
		hoverWindow int
		credential  bool
		drag        bool
		maximized   bool
	}
	for _, v := range []variant{
		{name: "chrome-light.png", dpi: 96},
		{name: "chrome-dark.png", dark: true, dpi: 96},
		{name: "chrome-125.png", dpi: 120},
		{name: "chrome-maximized.png", dpi: 96, maximized: true},
		{name: "chrome-title-hover.png", dpi: 96, hoverWindow: windowButtonClose},
		{name: "chrome-retrying.png", dpi: 96, status: "retrying"},
		{name: "chrome-stopped.png", dpi: 96, status: "stopped"},
		{name: "chrome-loading.png", dpi: 96, loading: true},
		{name: "chrome-credential.png", dpi: 96, credential: true},
		{name: "chrome-drag.png", dpi: 96, drag: true},
		{name: "chrome-overflow.png", dpi: 96, width: 640, tabs: 8},
	} {
		w.dark = v.dark
		w.dpi = v.dpi
		w.active = 1
		w.status = v.status
		w.hoverWindow = v.hoverWindow
		w.previewMaximized = v.maximized
		w.dragActive = v.drag
		w.dragTab = 1
		w.dragX = w.s(320)
		w.dragY = w.s(20)
		w.credentialPrompt = nil
		if v.credential {
			w.credentialPrompt = &credentialPrompt{
				Site: "内部系统", Host: "internal.example.com", Username: "alice", Password: "secret",
			}
		}
		if w.status == "" {
			w.status = "connected"
		}
		w.tabs = w.tabs[:4]
		w.tabs[1].state.Loading = v.loading
		for len(w.tabs) < v.tabs {
			i := len(w.tabs)
			w.tabs = append(w.tabs, &browserTab{id: "tab-extra", name: fmt.Sprintf("扩展标签 %d · service.internal", i), url: "https://service.internal/"})
		}
		if v.tabs > 4 {
			w.active = len(w.tabs) - 1
			w.ensureTabVisible(w.active)
			setWindowPos(window.hwnd, -32768, -32768, v.width, 520)
		}
		w.layout()
		img := captureWindow(t, w, w.paintChrome)
		name := "../../.cache/chrome-preview/" + v.name
		file, err := os.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(file, img); err != nil {
			file.Close()
			t.Fatal(err)
		}
		file.Close()
		t.Logf("wrote %s", name)
	}
}

func TestChromeTabTitleFade(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	defer w.releaseBackBuffer()
	w.tabs[1].name = ""
	for _, tc := range []struct {
		dpi           uint32
		dark          bool
		active, hover int
	}{
		{96, false, 1, -1},
		{120, true, 0, 1},
		{144, true, 0, -1},
	} {
		w.dpi, w.dark, w.active, w.hoverTab = tc.dpi, tc.dark, tc.active, tc.hover
		setWindowPos(window.hwnd, -32768, -32768, w.s(900), w.s(520))
		hit := w.tabHits(w.tabLayout())[1]
		titleRect := hit.rect
		titleRect.Top, titleRect.Bottom = w.tabBarTop(), w.tabBarBottom()
		titleRect.Left += w.s(40)
		titleRect.Right = hit.closeRect.Left - w.s(3)
		fadeStart := titleRect.Right - w.s(18)
		theme := w.chromeTheme()
		foreground, weight := theme.secondary, int32(400)
		if w.active == 1 {
			foreground, weight = theme.text, 500
		}
		capture := func(paint func(uintptr)) *image.NRGBA {
			return captureWindow(t, w, func(hdc uintptr) {
				width, height := window.clientSize()
				backDC := w.ensureBackBuffer(width, height)
				if backDC == 0 {
					t.Fatal("failed to create the chrome back buffer")
				}
				paint(backDC)
				procBitBlt.Call(hdc, 0, 0, uintptr(width), uintptr(height), backDC, 0, 0, srcCopy)
			})
		}
		blank := capture(w.paintChrome)
		for _, title := range []string{"短标题", strings.Repeat("W", 60)} {
			long := title != "短标题"
			w.tabs[1].title = title
			actual := capture(w.paintChrome)
			w.tabs[1].title = ""
			plain := capture(func(hdc uintptr) {
				w.paintChrome(hdc)
				drawTextLine(hdc, titleRect, title, w.fontHeight(10), weight, chromeFace, foreground, dtLeft)
			})
			partialFade := false
			for y := int(hit.rect.Top); y < int(hit.rect.Bottom); y++ {
				for x := int(hit.rect.Left); x < int(hit.rect.Right); x++ {
					got, want := actual.NRGBAAt(x, y), plain.NRGBAAt(x, y)
					if !long || x < int(fadeStart) || x >= int(titleRect.Right) {
						if got != want {
							t.Fatalf("DPI %d: unexpected fade at (%d,%d): %v, want %v", tc.dpi, x, y, got, want)
						}
						continue
					}
					bg := blank.NRGBAAt(x, y)
					if x == int(titleRect.Right)-1 && got != bg {
						t.Fatalf("DPI %d: at the title edge got %v, want background %v", tc.dpi, got, bg)
					}
					if got != bg && got != want && absInt32(int32(got.R)-int32(bg.R)) < absInt32(int32(want.R)-int32(bg.R)) {
						partialFade = true
					}
				}
			}
			if long && !partialFade {
				t.Fatalf("DPI %d: no partially faded title pixels", tc.dpi)
			}
		}
	}
}

func colorImage(red, green, blue uint8) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: red, G: green, B: blue, A: 255})
		}
	}
	return img
}

func captureWindow(t *testing.T, w *TunnelWindow, paint func(uintptr)) *image.NRGBA {
	t.Helper()
	width, height := w.window.clientSize()
	screen, _, _ := procGetDC.Call(w.window.hwnd)
	if screen == 0 {
		t.Fatal("GetDC failed")
	}
	defer procReleaseDC.Call(w.window.hwnd, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		t.Fatal("CreateCompatibleDC failed")
	}
	defer procDeleteDC.Call(mem)
	info := bitmapInfo{Header: bitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: width, Height: -height,
		Planes: 1, BitCount: 32, Compression: 0,
	}}
	var bits unsafe.Pointer
	bitmap, _, _ := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		t.Fatal("CreateDIBSection failed")
	}
	defer procDeleteObject.Call(bitmap)
	old, _, _ := procSelectObject.Call(mem, bitmap)
	defer procSelectObject.Call(mem, old)
	paint(mem)
	procGdiFlush.Call()
	img := image.NewNRGBA(image.Rect(0, 0, int(width), int(height)))
	src := unsafe.Slice((*byte)(bits), int(width)*int(height)*4)
	for i := 0; i < len(src); i += 4 {
		img.Pix[i] = src[i+2]
		img.Pix[i+1] = src[i+1]
		img.Pix[i+2] = src[i]
		img.Pix[i+3] = 255
	}
	return img
}

func TestChromeTabSurfaces(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	w.tabs = append(w.tabs, &browserTab{name: "服务状态"}) // the last two tabs are both inactive
	for _, dark := range []bool{false, true} {
		for _, dpi := range []uint32{96, 120, 144} {
			w.dark, w.dpi = dark, dpi
			setWindowPos(window.hwnd, -32768, -32768, w.s(1000), w.s(420))
			hits := w.tabHits(w.tabLayout())
			active := hits[1].rect
			theme := w.chromeTheme()
			img := captureWindow(t, w, w.paintChrome)
			check := func(x, y int32, want uint32) {
				t.Helper()
				pixel := img.NRGBAAt(int(x), int(y))
				if got := colorRef(uint32(pixel.R), uint32(pixel.G), uint32(pixel.B)); got != want {
					t.Fatalf("dark=%t DPI=%d pixel (%d,%d) = %#06x, want %#06x", dark, dpi, x, y, got, want)
				}
			}
			radius := w.s(tabCornerDiameter / 2)
			mid := (active.Left + active.Right) / 2
			check(mid, active.Bottom-1, theme.card)
			check(mid, active.Bottom, theme.card)
			for _, x := range []int32{active.Left + radius - 1, active.Right - radius} {
				check(x, active.Top, theme.bg)
				check(x, active.Bottom-radius, theme.bg)
				check(x, active.Bottom-1, theme.card)
			}
			y := w.topBarHeight() / 2
			check(active.Left, y, theme.bg)
			check(hits[2].rect.Left, y, theme.bg)
			divider := hits[3].rect.Left
			check(divider, y, theme.border)
			check(divider, y-w.s(8)-1, theme.bg)
			for i, x := range []int32{divider - 1, divider} {
				if hit, ok := w.tabHitAt(x, y); !ok || hit.index != 2+i {
					t.Fatalf("DPI %d divider hit at %d: tab=%d ok=%t", dpi, x, hit.index, ok)
				}
			}
		}
	}
}
