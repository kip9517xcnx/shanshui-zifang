//go:build windows

package browserhost

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"strings"
	"time"
	"unsafe"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

const (
	diNormal = 0x0003
)

type faviconChangedHandler struct {
	page *Page
}

func (h *faviconChangedHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *faviconChangedHandler) AddRef() uintptr {
	return 1
}

func (h *faviconChangedHandler) Release() uintptr {
	return 1
}

func (h *faviconChangedHandler) FaviconChanged(_ *com.ICoreWebView2, _ *com.IUnknown) uintptr {
	if h != nil && h.page != nil && h.page.onFavicon != nil {
		h.page.onFavicon()
	}
	return 0
}

type faviconCompletedHandler struct {
	window *TunnelWindow
	tab    *browserTab
}

func (h *faviconCompletedHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *faviconCompletedHandler) AddRef() uintptr {
	return 1
}

func (h *faviconCompletedHandler) Release() uintptr {
	return 1
}

func (h *faviconCompletedHandler) GetFaviconCompleted(errorCode uintptr, result *com.IStream) uintptr {
	if h == nil || h.window == nil || h.tab == nil {
		return 0
	}
	// WebView2 owns the stream passed to this callback.
	if errorCode != 0 || result == nil {
		h.window.completeFavicon(h.tab, 0)
		return 0
	}
	data, err := io.ReadAll(result)
	if err != nil || len(data) == 0 {
		h.window.completeFavicon(h.tab, 0)
		return 0
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		h.window.completeFavicon(h.tab, 0)
		return 0
	}
	h.window.completeFavicon(h.tab, createFaviconIcon(img))
	return 0
}

// queueFavicon schedules a favicon request after the current WebView2 event
// callback returns. Calling COM methods re-entrantly from FaviconChanged or
// NavigationCompleted can stall browser UI such as the save-password prompt.
func (w *TunnelWindow) queueFavicon(tab *browserTab) {
	if w == nil || tab == nil || tab.home || w.window == nil || w.window.hwnd == 0 {
		return
	}
	w.faviconMu.Lock()
	if tab.closed || tab.faviconQueued {
		w.faviconMu.Unlock()
		return
	}
	tab.faviconQueued = true
	w.faviconQueue = append(w.faviconQueue, tab)
	w.faviconMu.Unlock()
	procPostMessageW.Call(w.window.hwnd, wmAppFavicon, 0, 0)
}

func (w *TunnelWindow) processFaviconQueue() {
	if w == nil {
		return
	}
	for {
		w.faviconMu.Lock()
		if len(w.faviconQueue) == 0 {
			w.faviconMu.Unlock()
			return
		}
		tab := w.faviconQueue[0]
		w.faviconQueue = w.faviconQueue[1:]
		if tab != nil {
			tab.faviconQueued = false
		}
		w.faviconMu.Unlock()
		if tab == nil || tab.closed {
			continue
		}
		w.requestFavicon(tab)
	}
}

// requestFavicon asks WebView2 for the current tab icon. FaviconChanged may
// fire several times during a load; the pending flag keeps one request at a
// time and the latest event retries after the current one finishes.
func (w *TunnelWindow) requestFavicon(tab *browserTab) {
	if w == nil || tab == nil || tab.home || tab.page == nil {
		return
	}
	if tab.page.remote != nil && !tab.page.internalPage {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		encoded, err := tab.page.remote.session.Favicon(ctx, tab.page.remote.context)
		cancel()
		if err != nil || !strings.HasPrefix(encoded, "data:image/png;base64,") {
			return
		}
		data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, "data:image/png;base64,"))
		if err != nil {
			return
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err == nil {
			w.completeFavicon(tab, createFaviconIcon(img))
		}
		return
	}
	webview := tab.page.webview15
	if webview == nil {
		return
	}
	handler := com.NewICoreWebView2GetFaviconCompletedHandler(&faviconCompletedHandler{window: w, tab: tab})
	w.faviconMu.Lock()
	if tab.closed {
		w.faviconMu.Unlock()
		return
	}
	if tab.faviconPending {
		tab.faviconRetry = true
		w.faviconMu.Unlock()
		return
	}
	tab.faviconPending = true
	tab.faviconHandler = handler
	w.faviconMu.Unlock()

	if err := webview.GetFavicon(com.COREWEBVIEW2_FAVICON_IMAGE_FORMAT_PNG, handler); err != nil {
		w.completeFavicon(tab, 0)
	}
}

func (w *TunnelWindow) completeFavicon(tab *browserTab, icon uintptr) {
	if w == nil || tab == nil {
		if icon != 0 {
			destroyTaskbarIcon(icon)
		}
		return
	}
	w.faviconMu.Lock()
	tab.faviconPending = false
	if tab.closed {
		w.faviconMu.Unlock()
		if icon != 0 {
			destroyTaskbarIcon(icon)
		}
		return
	}
	old := tab.favicon
	if icon != 0 {
		tab.favicon = icon
	}
	retry := tab.faviconRetry
	tab.faviconRetry = false
	w.faviconMu.Unlock()
	if old != 0 {
		destroyTaskbarIcon(old)
	}
	if icon != 0 {
		w.invalidate()
	}
	if retry {
		w.queueFavicon(tab)
	}
}

func (w *TunnelWindow) clearTabFavicon(tab *browserTab) {
	if w == nil || tab == nil {
		return
	}
	w.faviconMu.Lock()
	icon := tab.favicon
	tab.favicon = 0
	w.faviconMu.Unlock()
	if icon != 0 {
		destroyTaskbarIcon(icon)
	}
}

// createFaviconIcon converts a decoded PNG favicon into a 32-bit HICON. The
// icon owns copies of both bitmaps, so the DIB and mask are released here.
func createFaviconIcon(img image.Image) uintptr {
	if img == nil {
		return 0
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 || width > 256 || height > 256 {
		return 0
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, screen)

	info := iconBitmapInfo{Header: iconBitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(iconBitmapInfoHeader{})), Width: int32(width), Height: -int32(height),
		Planes: 1, BitCount: 32, Compression: 0,
	}}
	var bits unsafe.Pointer
	bitmap, _, _ := procIconCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(bitmap)

	pixels := unsafe.Slice((*byte)(bits), width*height*4)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			color := toNRGBA(img.At(bounds.Min.X+x, bounds.Min.Y+y))
			offset := (y*width + x) * 4
			pixels[offset] = color.B
			pixels[offset+1] = color.G
			pixels[offset+2] = color.R
			pixels[offset+3] = color.A
		}
	}

	rowBytes := ((width + 31) / 32) * 4
	maskBits := make([]byte, rowBytes*height)
	mask, _, _ := procCreateBitmap.Call(uintptr(width), uintptr(height), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	if mask == 0 {
		return 0
	}
	defer procDeleteObject.Call(mask)

	iconInfo := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: bitmap}
	icon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&iconInfo)))
	return icon
}

func toNRGBA(value color.Color) color.NRGBA {
	if nrgba, ok := value.(color.NRGBA); ok {
		return nrgba
	}
	return color.NRGBAModel.Convert(value).(color.NRGBA)
}
