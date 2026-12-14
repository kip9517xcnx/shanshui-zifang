//go:build windows

package browserhost

import (
	"log"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	overlayKindTooltip = iota
	overlayKindNotice
	overlayKindClosing
)

const (
	overlayWmMouseActivate  = 0x0021
	overlayHtTransparent    = ^uintptr(0)
	overlayMaNoActivate     = 3
	overlayWsPopup          = 0x80000000
	overlayWsExToolWindow   = 0x00000080
	overlayWsExNoActivate   = 0x08000000
	overlayWsExTopmost      = 0x00000008
	overlaySwHide           = 0
	overlaySwShowNoActivate = 4
	overlaySwpNoActivate    = 0x0010
	overlaySwpShowWindow    = 0x0040
)

type overlayWindow struct {
	owner *TunnelWindow
	text  string
	kind  int
}

var (
	overlayWindows = struct {
		sync.Mutex
		items map[uintptr]*overlayWindow
	}{items: map[uintptr]*overlayWindow{}}

	overlayClassOnce = sync.Once{}
	overlayClassName = windows.StringToUTF16Ptr("ShanShuiOverlayWindow")

	procIsWindowVisible    = user32.NewProc("IsWindowVisible")
	procSetWindowRgn       = user32.NewProc("SetWindowRgn")
	procCreateRoundRectRgn = gdi32.NewProc("CreateRoundRectRgn")
)

func lookupOverlay(hwnd uintptr) *overlayWindow {
	overlayWindows.Lock()
	defer overlayWindows.Unlock()
	return overlayWindows.items[hwnd]
}

func ensureOverlayClass() {
	overlayClassOnce.Do(func() {
		hInstance, _, _ := procGetModuleHandleW.Call(0)
		wc := wndClassExW{
			CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
			Style:         csHRedraw | csVRedraw,
			LpfnWndProc:   windows.NewCallback(overlayProc),
			HInstance:     windows.Handle(hInstance),
			LpszClassName: overlayClassName,
		}
		if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
			log.Printf("overlay window class registration failed: %v", err)
		}
	})
}

func overlayProc(hwnd, message, wparam, lparam uintptr) uintptr {
	switch message {
	case wmNCHitTest:
		if o := lookupOverlay(hwnd); o != nil && o.kind == overlayKindClosing {
			return htClient
		}
		return overlayHtTransparent
	case overlayWmMouseActivate:
		return overlayMaNoActivate
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		if overlay := lookupOverlay(hwnd); overlay != nil {
			overlay.paint(hwnd)
		}
		return 0
	case wmTimer:
		if wparam == closeFrameTimer {
			if o := lookupOverlay(hwnd); o != nil && o.kind == overlayKindClosing && o.owner.closing.motion {
				o.owner.tickProgressMark(hwnd, readClientRect(hwnd), o.owner.closing.started)
			}
			return 0
		}
	case wmDestroy:
		overlayWindows.Lock()
		delete(overlayWindows.items, hwnd)
		overlayWindows.Unlock()
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wparam, lparam)
	return r
}

func (o *overlayWindow) paint(hwnd uintptr) {
	hdc, ps := beginPaint(hwnd)
	defer endPaint(hwnd, &ps)
	var client rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&client)))
	if client.Right <= 0 || client.Bottom <= 0 {
		return
	}
	w := o.owner
	if w == nil {
		return
	}
	if o.kind == overlayKindClosing {
		w.paintBrowserProgress(hdc, client, w.closing.started, w.closing.motion, closingLabel)
		return
	}
	theme := w.chromeTheme()
	fillRect(hdc, client, theme.card)
	roundFill(hdc, client, w.s(8), theme.card, theme.border)
	textRect := rect{Left: w.s(10), Top: 0, Right: client.Right - w.s(10), Bottom: client.Bottom}
	if o.kind == overlayKindNotice {
		dot := w.s(7)
		top := (client.Bottom - dot) / 2
		fillCircle(hdc, rect{Left: w.s(12), Top: top, Right: w.s(12) + dot, Bottom: top + dot}, theme.warning)
		textRect.Left = w.s(12) + dot + w.s(8)
	}
	drawTextLine(hdc, textRect, o.text, w.fontHeight(9), 400, chromeFace, theme.text, dtLeft|dtVCenter|dtSingleLine|dtEndEllipsis)
}

func (w *TunnelWindow) ensureOverlay(kind int) uintptr {
	if w == nil || w.window == nil || w.window.hwnd == 0 {
		return 0
	}
	ensureOverlayClass()
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	exStyle, style := uintptr(overlayWsExToolWindow|overlayWsExNoActivate|overlayWsExTopmost), uintptr(overlayWsPopup)
	if kind == overlayKindNotice || kind == overlayKindClosing {
		// Clip browser surfaces to their own window, including while it is minimized.
		exStyle, style = overlayWsExNoActivate, 0x40000000|0x04000000 // WS_CHILD | WS_CLIPSIBLINGS
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(overlayClassName)),
		0,
		style,
		0, 0, 0, 0,
		w.window.hwnd, 0, hInstance, 0,
	)
	if hwnd == 0 {
		return 0
	}
	overlayWindows.Lock()
	overlayWindows.items[hwnd] = &overlayWindow{owner: w, kind: kind}
	overlayWindows.Unlock()
	return hwnd
}

func (w *TunnelWindow) showOverlay(hwnd uintptr, text string, anchor rect) {
	overlay := lookupOverlay(hwnd)
	if overlay == nil || w == nil || w.window == nil {
		return
	}
	overlay.text = text

	width := w.measureText(text) + w.s(28)
	if overlay.kind == overlayKindNotice {
		width += w.s(20)
	}
	if width > w.s(420) {
		width = w.s(420)
	}
	if width < w.s(80) {
		width = w.s(80)
	}
	height := w.s(32)

	var x, y int32
	var insertAfter uintptr // HWND_TOP among this browser's children
	if overlay.kind == overlayKindNotice {
		page := w.contentRect()
		x, y = page.Right-width-w.s(18), page.Bottom-height-w.s(18)
	} else {
		insertAfter = ^uintptr(0) // HWND_TOPMOST for the tooltip popup
		x, y = clientToScreen(w.window.hwnd, anchor.Left, anchor.Bottom+w.s(6))
		if !w.overlayOffscreen {
			candidate := rect{Left: x, Top: y, Right: x + width, Bottom: y + height}
			if work, ok := monitorWorkAreaForRect(candidate); ok {
				x = max(work.Left, min(x, work.Right-width))
				y = max(work.Top, min(y, work.Bottom-height))
			}
		}
	}
	procSetWindowPos.Call(
		hwnd, insertAfter,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		overlaySwpNoActivate,
	)
	if region, _, _ := procCreateRoundRectRgn.Call(0, 0, uintptr(width+1), uintptr(height+1), uintptr(w.s(16)), uintptr(w.s(16))); region != 0 {
		procSetWindowRgn.Call(hwnd, region, 1)
	}
	procShowWindow.Call(hwnd, overlaySwShowNoActivate)
	invalidateWindow(hwnd)
	procUpdateWindow.Call(hwnd)
}

func (w *TunnelWindow) destroyOverlay(hwnd *uintptr) {
	if hwnd == nil || *hwnd == 0 {
		return
	}
	address := *hwnd
	*hwnd = 0
	overlayWindows.Lock()
	delete(overlayWindows.items, address)
	overlayWindows.Unlock()
	procDestroyWindow.Call(address)
}

func (w *TunnelWindow) invalidateOverlays() {
	if w.tooltipOverlay != 0 {
		invalidateWindow(w.tooltipOverlay)
	}
	if w.noticeOverlay != 0 {
		invalidateWindow(w.noticeOverlay)
	}
}

func (w *TunnelWindow) destroyOverlays() {
	w.clearTooltipHover()
	w.destroyOverlay(&w.tooltipOverlay)
	w.destroyOverlay(&w.noticeOverlay)
}

func clientToScreen(hwnd uintptr, x, y int32) (int32, int32) {
	p := point{X: x, Y: y}
	procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	return p.X, p.Y
}

func windowIsVisible(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}
