//go:build windows

package browserhost

import (
	"fmt"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	ole32    = windows.NewLazySystemDLL("ole32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")

	procRegisterClassExW    = user32.NewProc("RegisterClassExW")
	procCreateWindowExW     = user32.NewProc("CreateWindowExW")
	procDefWindowProcW      = user32.NewProc("DefWindowProcW")
	procGetMessageW         = user32.NewProc("GetMessageW")
	procPeekMessageW        = user32.NewProc("PeekMessageW")
	procTranslateMessage    = user32.NewProc("TranslateMessage")
	procDispatchMessageW    = user32.NewProc("DispatchMessageW")
	procPostQuitMessage     = user32.NewProc("PostQuitMessage")
	procDestroyWindow       = user32.NewProc("DestroyWindow")
	procShowWindow          = user32.NewProc("ShowWindow")
	procSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	procGetForegroundWindow = user32.NewProc("GetForegroundWindow")
	procLoadCursorW         = user32.NewProc("LoadCursorW")
	procGetClientRect       = user32.NewProc("GetClientRect")
	procGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
	procCoInitializeEx      = ole32.NewProc("CoInitializeEx")
	procSendMessageW        = user32.NewProc("SendMessageW")
	procPostMessageW        = user32.NewProc("PostMessageW")
	procGetStockObject      = gdi32.NewProc("GetStockObject")
	procOpenClipboard       = user32.NewProc("OpenClipboard")
	procCloseClipboard      = user32.NewProc("CloseClipboard")
	procEmptyClipboard      = user32.NewProc("EmptyClipboard")
	procSetClipboardData    = user32.NewProc("SetClipboardData")
	procGlobalAlloc         = kernel32.NewProc("GlobalAlloc")
	procGlobalFree          = kernel32.NewProc("GlobalFree")
	procGlobalLock          = kernel32.NewProc("GlobalLock")
	procGlobalUnlock        = kernel32.NewProc("GlobalUnlock")
)

const (
	csHRedraw = 0x0002
	csVRedraw = 0x0001

	wsOverlappedWindow = 0x00CF0000
	swShowNoActivate   = 4

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	sizeMinimized   = 1 // WM_SIZE notification, distinct from the ShowWindow commands
	wmClose         = 0x0010
	wmQuit          = 0x0012
	wmCommand       = 0x0111
	wmApp           = 0x8000
	wmGetMinMaxInfo = 0x0024
	// wmAppPopup runs a queued popup tab creation after the WebView2
	// NewWindowRequested callback has returned.
	wmAppPopup = wmApp + 1
	// wmAppFavicon runs favicon fetching after the current WebView2 event
	// callback returns, avoiding re-entrant COM calls during navigation.
	wmAppFavicon  = wmApp + 2
	wmAppShortcut = wmApp + 3

	wsClipChildren = 0x02000000
	cfUnicodeText  = 13
	gmemMoveable   = 0x0042

	pmRemove = 0x0001
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CnClsExtra    int32
	CbWndExtra    int32
	HInstance     windows.Handle
	HIcon         windows.Handle
	HCursor       windows.Handle
	HbrBackground windows.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       windows.Handle
}

type rect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type point struct {
	X int32
	Y int32
}

type minMaxInfo struct {
	Reserved     point
	MaxSize      point
	MaxPosition  point
	MinTrackSize point
	MaxTrackSize point
}

type msg struct {
	Hwnd     syscall.Handle
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	Pt       point
	LPrivate uint32
}

// nativeWindow owns a browser host HWND. Its layout callbacks run on the UI thread.
type nativeWindow struct {
	hwnd            uintptr
	maximized       bool
	onClose         func()
	onSize          func(width, height int32)
	onCommand       func(id int)
	onKeyDown       func(key, flags uintptr) bool
	onMessage       func(message, wparam, lparam uintptr) bool
	onMessageResult func(message, wparam, lparam uintptr) (uintptr, bool)
	onDestroy       func()

	lastClient rect // last usable client area for layout while minimized
}

type windowBounds struct {
	X         int32
	Y         int32
	Width     int32
	Height    int32
	Maximized bool
}

var nativeWindows = struct {
	sync.Mutex
	items map[uintptr]*nativeWindow
}{items: make(map[uintptr]*nativeWindow)}

func registerNativeWindow(w *nativeWindow) {
	nativeWindows.Lock()
	nativeWindows.items[w.hwnd] = w
	nativeWindows.Unlock()
}

func unregisterNativeWindow(hwnd uintptr) {
	nativeWindows.Lock()
	delete(nativeWindows.items, hwnd)
	nativeWindows.Unlock()
}

func lookupNativeWindow(hwnd uintptr) *nativeWindow {
	nativeWindows.Lock()
	defer nativeWindows.Unlock()
	return nativeWindows.items[hwnd]
}

func normalizeWindowBounds(bounds windowBounds) windowBounds {
	if bounds.Width < 560 || bounds.Height < 360 {
		bounds.Width = 1100
		bounds.Height = 760
	}
	if bounds.Width > 20000 {
		bounds.Width = 20000
	}
	if bounds.Height > 20000 {
		bounds.Height = 20000
	}
	candidate := rect{Left: bounds.X, Top: bounds.Y, Right: bounds.X + bounds.Width, Bottom: bounds.Y + bounds.Height}
	work, ok := monitorWorkAreaForRect(candidate)
	if !ok {
		screenWidth, _, _ := procGetSystemMetrics.Call(0)
		screenHeight, _, _ := procGetSystemMetrics.Call(1)
		if screenWidth > 0 && int32(screenWidth) < bounds.Width {
			bounds.Width = int32(screenWidth)
		}
		if screenHeight > 0 && int32(screenHeight) < bounds.Height {
			bounds.Height = int32(screenHeight)
		}
		bounds.X = (int32(screenWidth) - bounds.Width) / 2
		bounds.Y = (int32(screenHeight) - bounds.Height) / 2
		return bounds
	}
	workWidth := work.Right - work.Left
	workHeight := work.Bottom - work.Top
	if bounds.Width > workWidth {
		bounds.Width = workWidth
	}
	if bounds.Height > workHeight {
		bounds.Height = workHeight
	}
	// Keep a meaningful part of the title bar within the monitor's work area.
	visibleX := int32(120)
	visibleY := int32(40)
	if bounds.X+bounds.Width < work.Left+visibleX || bounds.X > work.Right-visibleX ||
		bounds.Y+bounds.Height < work.Top+visibleY || bounds.Y > work.Bottom-visibleY {
		bounds.X = work.Left + (workWidth-bounds.Width)/2
		bounds.Y = work.Top + (workHeight-bounds.Height)/2
		return bounds
	}
	if bounds.X < work.Left {
		bounds.X = work.Left
	}
	if bounds.X+bounds.Width > work.Right {
		bounds.X = work.Right - bounds.Width
	}
	if bounds.Y < work.Top {
		bounds.Y = work.Top
	}
	if bounds.Y+bounds.Height > work.Bottom {
		bounds.Y = work.Bottom - bounds.Height
	}
	return bounds
}

func currentWindowBounds(hwnd uintptr) (windowBounds, bool) {
	if hwnd == 0 {
		return windowBounds{}, false
	}
	var placement windowPlacementState
	placement.Length = uint32(unsafe.Sizeof(windowPlacementState{}))
	if ok, _, _ := procGetWindowPlacement.Call(hwnd, uintptr(unsafe.Pointer(&placement))); ok == 0 {
		return windowBounds{}, false
	}
	normal := placement.RcNormalPosition
	width := normal.Right - normal.Left
	height := normal.Bottom - normal.Top
	if width < 320 || height < 240 {
		var windowRect rect
		procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&windowRect)))
		normal = windowRect
		width = normal.Right - normal.Left
		height = normal.Bottom - normal.Top
	}
	if width < 320 || height < 240 {
		return windowBounds{}, false
	}
	return windowBounds{
		X: normal.Left, Y: normal.Top, Width: width, Height: height,
		Maximized: placement.ShowCmd == swMaximize,
	}, true
}

func createWindow(title string, visible bool) (*nativeWindow, error) {
	return createWindowInternal(title, visible, false, nil)
}

// createChromeWindow creates a browser window whose client area covers the
// whole frame. The caller installs onMessage/onMessageResult and then calls
// refreshWindowFrame before showing it, so the native caption never appears.
func createChromeWindow(title string, visible bool) (*nativeWindow, error) {
	return createWindowInternal(title, visible, true, nil)
}

func createChromeWindowWithBounds(title string, visible bool, bounds *windowBounds) (*nativeWindow, error) {
	return createWindowInternal(title, visible, true, bounds)
}

func createWindowInternal(title string, visible, deferShow bool, bounds *windowBounds) (*nativeWindow, error) {
	className := windows.StringToUTF16Ptr("ShanShuiBrowserHostWindow")
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	cursor, _, _ := procLoadCursorW.Call(0, uintptr(32512)) // IDC_ARROW

	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		Style:         csHRedraw | csVRedraw,
		LpfnWndProc:   windows.NewCallback(windowProc),
		HInstance:     windows.Handle(hInstance),
		HCursor:       windows.Handle(cursor),
		HbrBackground: windows.Handle(6), // COLOR_WINDOW + 1
		LpszClassName: className,
	}
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		if errno, ok := err.(syscall.Errno); ok && errno != 1410 { // ERROR_CLASS_ALREADY_EXISTS
			return nil, fmt.Errorf("RegisterClassExW: %w", err)
		}
	}

	titlePtr := windows.StringToUTF16Ptr(title)
	exStyle := uintptr(0)
	style := uintptr(wsOverlappedWindow | wsClipChildren)
	x, y := uintptr(0x80000000), uintptr(0x80000000) // CW_USEDEFAULT
	width, height := uintptr(1100), uintptr(760)
	showCmd := swShowNoActivate
	maximized := false
	if visible {
		showCmd = 5 // SW_SHOW
		if bounds != nil {
			normalized := normalizeWindowBounds(*bounds)
			x, y = uintptr(normalized.X), uintptr(normalized.Y)
			width, height = uintptr(normalized.Width), uintptr(normalized.Height)
			maximized = normalized.Maximized
		}
		if !deferShow {
			style |= 0x10000000 // WS_VISIBLE
		}
	} else {
		exStyle = 0x00000080 | 0x08000000 // WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE
		x, y = 0xFFFF8000, 0xFFFF8000     // off-screen
		width, height = 900, 700
	}
	hwnd, _, err := procCreateWindowExW.Call(
		exStyle,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(titlePtr)),
		style,
		x,
		y,
		width,
		height,
		0,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW: %w", err)
	}

	w := &nativeWindow{hwnd: hwnd, maximized: maximized}
	registerNativeWindow(w)
	if !deferShow {
		procShowWindow.Call(hwnd, uintptr(showCmd))
		if visible {
			procSetForegroundWindow.Call(hwnd)
		}
	}
	return w, nil
}

func windowProc(hwnd, message, wparam, lparam uintptr) uintptr {
	switch message {
	case wmGetMinMaxInfo:
		if lparam != 0 {
			dpi := getWindowDPI(hwnd)
			if dpi == 0 {
				dpi = 96
			}
			info := (*minMaxInfo)(unsafe.Pointer(lparam))
			info.MinTrackSize = point{
				X: int32(int64(560) * int64(dpi) / 96),
				Y: int32(int64(360) * int64(dpi) / 96),
			}
			return 0
		}
	case wmClose:
		if w := lookupNativeWindow(hwnd); w != nil && w.onClose != nil {
			w.onClose() // The owner destroys the HWND after its close work, not on a nested WM_CLOSE.
			return 0
		}
		procDestroyWindow.Call(hwnd)
		return 0
	case wmDestroy:
		if w := lookupNativeWindow(hwnd); w != nil && w.onDestroy != nil {
			w.onDestroy()
		}
		unregisterNativeWindow(hwnd)
		procPostQuitMessage.Call(0)
		return 0
	case wmSize:
		if wparam == sizeMinimized {
			return 0
		}
		if w := lookupNativeWindow(hwnd); w != nil {
			area := readClientRect(hwnd)
			if area.Right > 0 && area.Bottom > 0 {
				w.lastClient = area
				if w.onSize != nil {
					w.onSize(area.Right, area.Bottom)
				}
			}
		}
		return 0
	case wmCommand:
		if w := lookupNativeWindow(hwnd); w != nil && w.onCommand != nil {
			w.onCommand(int(uint16(wparam & 0xffff)))
		}
		return 0
	}
	if w := lookupNativeWindow(hwnd); w != nil {
		if w.onMessageResult != nil {
			if result, handled := w.onMessageResult(message, wparam, lparam); handled {
				return result
			}
		}
		if w.onMessage != nil && w.onMessage(message, wparam, lparam) {
			return 0
		}
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, message, wparam, lparam)
	return r
}

func (w *nativeWindow) clientSize() (int32, int32) {
	area := w.lastClient
	if area.Right == 0 { // Creation can precede the first WM_SIZE.
		area = readClientRect(w.hwnd)
	}
	return area.Right, area.Bottom
}

func readClientRect(hwnd uintptr) rect {
	var r rect
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	return r
}

func (w *nativeWindow) destroy() {
	if w != nil && w.hwnd != 0 {
		hwnd := w.hwnd
		w.hwnd = 0
		procDestroyWindow.Call(hwnd)
		unregisterNativeWindow(hwnd)
	}
}

func coInitialize() error {
	hr, _, _ := procCoInitializeEx.Call(0, 2) // COINIT_APARTMENTTHREADED
	if hr != 0 && hr != 1 {                   // S_OK or S_FALSE
		return syscall.Errno(hr)
	}
	return nil
}

func pumpOnce() bool {
	var m msg
	r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, pmRemove)
	if r == 0 {
		return false
	}
	if !dispatchNativeShortcut(m) {
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	return true
}

// pumpUntil pumps the Win32 message queue until done is ready or the timeout
// expires. WebView2 callbacks are delivered as window/thread messages, so the
// UI thread must keep pumping while waiting for them.
func pumpUntil(done func() bool, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if done() {
			return nil
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if done() {
		return nil
	}
	return fmt.Errorf("timed out waiting for WebView2 callback")
}

func runMessageLoop() {
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if r == 0 || r == ^uintptr(0) { // WM_QUIT or error
			return
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func showWindow(hwnd uintptr, visible bool) {
	cmd := uintptr(0)
	if visible {
		cmd = 5 // SW_SHOW
	}
	procShowWindow.Call(hwnd, cmd)
}

func focusWindow(hwnd uintptr) {
	if windowIsMinimized(hwnd) {
		procShowWindow.Call(hwnd, swRestore)
	}
	procSetForegroundWindow.Call(hwnd)
}

func copyTextToClipboard(hwnd uintptr, text string) error {
	if hwnd == 0 {
		return fmt.Errorf("missing clipboard owner window")
	}
	utf16, err := windows.UTF16FromString(text)
	if err != nil {
		return err
	}
	size := uintptr(len(utf16) * 2)
	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, size)
	if hMem == 0 {
		return fmt.Errorf("GlobalAlloc failed")
	}
	defer func() {
		if hMem != 0 {
			procGlobalFree.Call(hMem)
		}
	}()
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		return fmt.Errorf("GlobalLock failed")
	}
	dst := unsafe.Slice((*uint16)(unsafe.Pointer(ptr)), len(utf16))
	copy(dst, utf16)
	procGlobalUnlock.Call(hMem)
	for attempt := 0; ; attempt++ {
		if ok, _, err := procOpenClipboard.Call(hwnd); ok != 0 {
			break
		} else if attempt == 4 {
			return fmt.Errorf("OpenClipboard: %w", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	defer procCloseClipboard.Call()
	if ok, _, err := procEmptyClipboard.Call(); ok == 0 {
		return fmt.Errorf("EmptyClipboard: %w", err)
	}
	if ok, _, _ := procSetClipboardData.Call(cfUnicodeText, hMem); ok == 0 {
		return fmt.Errorf("SetClipboardData failed")
	}
	hMem = 0 // SetClipboardData transferred ownership to the system.
	return nil
}
