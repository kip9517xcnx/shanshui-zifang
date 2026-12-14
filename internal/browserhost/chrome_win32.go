//go:build windows

package browserhost

import (
	"math"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wmPaint          = 0x000F
	wmEraseBkgnd     = 0x0014
	wmSettingChange  = 0x001A
	wmSetCursor      = 0x0020
	wmNCMouseMove    = 0x00A0
	wmMouseMove      = 0x0200
	wmLButtonDown    = 0x0201
	wmLButtonUp      = 0x0202
	wmRButtonUp      = 0x0205
	wmMButtonDown    = 0x0207
	wmMouseWheel     = 0x020A
	wmMouseHWheel    = 0x020E
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02A3
	wmDpiChanged     = 0x02E0
	wmExitSizeMove   = 0x0232
	wmTimer          = 0x0113
	wmNCCalcSize     = 0x0083
	wmNCHitTest      = 0x0084
	wmPrint          = 0x0317
	wmPrintClient    = 0x0318
	wmThemeChanged   = 0x031A
	wmNCActivate     = 0x0086

	htClient      = 1
	htCaption     = 2
	htMaxButton   = 9
	htLeft        = 10
	htRight       = 11
	htTop         = 12
	htTopLeft     = 13
	htTopRight    = 14
	htBottom      = 15
	htBottomLeft  = 16
	htBottomRight = 17

	swMaximize = 3
	swMinimize = 6
	swRestore  = 9

	credentialNoticeTimer = 2

	srcCopy = 0x00CC0020

	dtLeft        = 0x0000
	dtCenter      = 0x0001
	dtRight       = 0x0002
	dtVCenter     = 0x0004
	dtSingleLine  = 0x0020
	dtNoPrefix    = 0x0800
	dtCalcRect    = 0x0400
	dtEndEllipsis = 0x8000

	tmeLeave = 0x00000002
	idcHand  = 32649

	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpNoMove       = 0x0002
	swpNoSize       = 0x0001
	swpFrameChanged = 0x0020
	swpShowWindow   = 0x0040
)

type paintStruct struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     rect
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

type trackMouseEvent struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

type nccalcSizeParams struct {
	Rgrc  [3]rect
	LpPos uintptr
}

type monitorInfo struct {
	CbSize    uint32
	RcMonitor rect
	RcWork    rect
	DwFlags   uint32
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type bitmapInfo struct {
	Header bitmapInfoHeader
	Colors [1]uint32
}

type windowPlacementState struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    point
	PtMaxPosition    point
	RcNormalPosition rect
}

var (
	procInvalidateRect         = user32.NewProc("InvalidateRect")
	procBeginPaint             = user32.NewProc("BeginPaint")
	procEndPaint               = user32.NewProc("EndPaint")
	procDrawTextW              = user32.NewProc("DrawTextW")
	procFillRect               = user32.NewProc("FillRect")
	procGetCursorPos           = user32.NewProc("GetCursorPos")
	procScreenToClient         = user32.NewProc("ScreenToClient")
	procSetCursor              = user32.NewProc("SetCursor")
	procSetCapture             = user32.NewProc("SetCapture")
	procReleaseCapture         = user32.NewProc("ReleaseCapture")
	procCreatePopupMenu        = user32.NewProc("CreatePopupMenu")
	procAppendMenuW            = user32.NewProc("AppendMenuW")
	procTrackPopupMenu         = user32.NewProc("TrackPopupMenu")
	procDestroyMenu            = user32.NewProc("DestroyMenu")
	procClientToScreen         = user32.NewProc("ClientToScreen")
	procTrackMouseEvent        = user32.NewProc("TrackMouseEvent")
	procGetDpiForWindow        = user32.NewProc("GetDpiForWindow")
	procGetWindowRect          = user32.NewProc("GetWindowRect")
	procGetWindowPlacement     = user32.NewProc("GetWindowPlacement")
	procSetWindowPos           = user32.NewProc("SetWindowPos")
	procUpdateWindow           = user32.NewProc("UpdateWindow")
	procSetTimer               = user32.NewProc("SetTimer")
	procKillTimer              = user32.NewProc("KillTimer")
	procIsZoomed               = user32.NewProc("IsZoomed")
	procIsIconic               = user32.NewProc("IsIconic")
	procMonitorFromWindow      = user32.NewProc("MonitorFromWindow")
	procMonitorFromRect        = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW        = user32.NewProc("GetMonitorInfoW")
	procGetSystemMetrics       = user32.NewProc("GetSystemMetrics")
	procGetDC                  = user32.NewProc("GetDC")
	procReleaseDC              = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC     = gdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = gdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection       = gdi32.NewProc("CreateDIBSection")
	procDeleteDC               = gdi32.NewProc("DeleteDC")
	procBitBlt                 = gdi32.NewProc("BitBlt")
	procStretchDIBits          = gdi32.NewProc("StretchDIBits")
	procRoundRect              = gdi32.NewProc("RoundRect")
	procEllipse                = gdi32.NewProc("Ellipse")
	procGradientFill           = windows.NewLazySystemDLL("msimg32.dll").NewProc("GradientFill")
	procPolyline               = gdi32.NewProc("Polyline")
	procCreateSolidBrush       = gdi32.NewProc("CreateSolidBrush")
	procCreatePen              = gdi32.NewProc("CreatePen")
	procSelectObject           = gdi32.NewProc("SelectObject")
	procDeleteObject           = gdi32.NewProc("DeleteObject")
	procSetBkMode              = gdi32.NewProc("SetBkMode")
	procSetBkColor             = gdi32.NewProc("SetBkColor")
	procSetTextColor           = gdi32.NewProc("SetTextColor")
	procCreateFontW            = gdi32.NewProc("CreateFontW")
	procDrawIconEx             = user32.NewProc("DrawIconEx")
	procIntersectClipRect      = gdi32.NewProc("IntersectClipRect")
	procSaveDC                 = gdi32.NewProc("SaveDC")
	procRestoreDC              = gdi32.NewProc("RestoreDC")
	procAlphaBlend             = windows.NewLazySystemDLL("msimg32.dll").NewProc("AlphaBlend")
	procDwmSetWindowAttr       = windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmSetWindowAttribute")
)

func setTitleBarDark(hwnd uintptr, dark bool) {
	if hwnd == 0 {
		return
	}
	value := int32(0)
	if dark {
		value = 1
	}
	for _, attribute := range []uintptr{20, 19} {
		result, _, _ := procDwmSetWindowAttr.Call(hwnd, attribute, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
		if result == 0 {
			return
		}
	}
}

func setWindowRounded(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	value := int32(2) // DWMWCP_ROUND
	procDwmSetWindowAttr.Call(hwnd, 33, uintptr(unsafe.Pointer(&value)), unsafe.Sizeof(value))
}

func showChromeWindow(hwnd uintptr, visible, maximized bool) {
	if hwnd == 0 {
		return
	}
	if visible {
		if maximized {
			procShowWindow.Call(hwnd, swMaximize)
		} else {
			procShowWindow.Call(hwnd, 5) // SW_SHOW
		}
		procSetForegroundWindow.Call(hwnd)
		return
	}
	procShowWindow.Call(hwnd, swShowNoActivate)
}

func windowIsMinimized(hwnd uintptr) bool {
	v, _, _ := procIsIconic.Call(hwnd)
	return v != 0
}

func windowIsZoomed(hwnd uintptr) bool {
	if hwnd == 0 {
		return false
	}
	result, _, _ := procIsZoomed.Call(hwnd)
	return result != 0
}

func monitorWorkArea(hwnd uintptr) (rect, bool) {
	monitor, _, _ := procMonitorFromWindow.Call(hwnd, 2) // MONITOR_DEFAULTTONEAREST
	if monitor == 0 {
		return rect{}, false
	}
	info := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	result, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return rect{}, false
	}
	return info.RcWork, true
}

func monitorWorkAreaForRect(r rect) (rect, bool) {
	monitor, _, _ := procMonitorFromRect.Call(uintptr(unsafe.Pointer(&r)), 2) // MONITOR_DEFAULTTONEAREST
	if monitor == 0 {
		return rect{}, false
	}
	info := monitorInfo{CbSize: uint32(unsafe.Sizeof(monitorInfo{}))}
	result, _, _ := procGetMonitorInfoW.Call(monitor, uintptr(unsafe.Pointer(&info)))
	if result == 0 {
		return rect{}, false
	}
	return info.RcWork, true
}

func invalidateWindow(hwnd uintptr) {
	if hwnd != 0 {
		procInvalidateRect.Call(hwnd, 0, 0)
	}
}

func getWindowDPI(hwnd uintptr) uint32 {
	r, _, _ := procGetDpiForWindow.Call(hwnd)
	if r == 0 {
		return 96
	}
	return uint32(r)
}

func setWindowPos(hwnd uintptr, x, y, width, height int32) {
	procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoZOrder|swpNoActivate)
}

func refreshWindowFrame(hwnd uintptr) {
	procSetWindowPos.Call(hwnd, 0, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoZOrder|swpNoActivate|swpFrameChanged)
}

func beginPaint(hwnd uintptr) (uintptr, paintStruct) {
	var ps paintStruct
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	return hdc, ps
}

func endPaint(hwnd uintptr, ps *paintStruct) {
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
}

func fillRect(hdc uintptr, r rect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), brush)
	procDeleteObject.Call(brush)
}

// GradientFill uses 16-bit RGB channels and two opposite corners of a rectangle.
func fillVerticalGradient(hdc uintptr, r rect, top, bottom uint32) {
	type vertex struct {
		x, y                    int32
		red, green, blue, alpha uint16
	}
	corner := func(x, y int32, color uint32) vertex {
		return vertex{x, y, uint16(byte(color)) << 8, uint16(byte(color>>8)) << 8, uint16(byte(color>>16)) << 8, 0}
	}
	vertices := [2]vertex{corner(r.Left, r.Top, top), corner(r.Right, r.Bottom, bottom)}
	ends := [2]uint32{0, 1}
	if ok, _, _ := procGradientFill.Call(hdc, uintptr(unsafe.Pointer(&vertices[0])), 2, uintptr(unsafe.Pointer(&ends[0])), 1, 1); ok == 0 {
		fillRect(hdc, r, bottom)
	}
}

// The same mountain and water strokes as the management window's brand mark.
func drawMountainMark(hdc uintptr, r rect, color uint32, stroke int32) {
	pt := func(x, y int32) point { return point{r.Left + (r.Right-r.Left)*x/48, r.Top + (r.Bottom-r.Top)*y/48} }
	ridge := [...]point{pt(9, 32), pt(18, 17), pt(25, 26), pt(31, 14), pt(40, 32)}
	water := [...]point{pt(10, 38), pt(14, 36), pt(21, 39), pt(28, 36), pt(36, 38)}
	pen, _, _ := procCreatePen.Call(0, uintptr(stroke), uintptr(color))
	if pen == 0 {
		return
	}
	old, _, _ := procSelectObject.Call(hdc, pen)
	procPolyline.Call(hdc, uintptr(unsafe.Pointer(&ridge[0])), uintptr(len(ridge)))
	procPolyline.Call(hdc, uintptr(unsafe.Pointer(&water[0])), uintptr(len(water)))
	procSelectObject.Call(hdc, old)
	procDeleteObject.Call(pen)
}

// The upper corners round into the tab. The lower corners curve outward and
// end flush with the toolbar. Only these four small tiles need antialiasing.
func fillJoinedTab(hdc uintptr, slot rect, radius int32, surface, rail uint32) {
	body := rect{slot.Left + radius, slot.Top, slot.Right - radius, slot.Bottom}
	fillRect(hdc, body, surface)
	// DIB pixels use RGB byte order in a DWORD, the reverse of a Win32 COLORREF.
	fg, bg := colorRef(surface>>16, surface>>8, surface), colorRef(rail>>16, rail>>8, rail)
	area := radius * radius
	pixels := make([]uint32, 4*area)
	topLeft, topRight := pixels[:area], pixels[area:2*area]
	bottomLeft, bottomRight := pixels[2*area:3*area], pixels[3*area:]
	for y := int32(0); y < radius; y++ {
		for x := int32(0); x < radius; x++ {
			distance := math.Hypot(float64(radius-x)-0.5, float64(radius-y)-0.5)
			coverage := min(1.0, max(0.0, float64(radius)+0.5-distance))
			upper, lower := mixRGB(bg, fg, coverage), mixRGB(fg, bg, coverage)
			reverseX, reverseY := radius-1-x, radius-1-y
			topLeft[y*radius+x], topRight[y*radius+reverseX] = upper, upper
			bottomLeft[reverseY*radius+reverseX], bottomRight[reverseY*radius+x] = lower, lower
		}
	}
	drawRGBPixels(hdc, body.Left, slot.Top, radius, radius, topLeft)
	drawRGBPixels(hdc, body.Right-radius, slot.Top, radius, radius, topRight)
	drawRGBPixels(hdc, slot.Left, slot.Bottom-radius, radius, radius, bottomLeft)
	drawRGBPixels(hdc, body.Right, slot.Bottom-radius, radius, radius, bottomRight)
}

func drawRGBPixels(hdc uintptr, x, y, width, height int32, pixels []uint32) {
	info := bitmapInfo{Header: bitmapInfoHeader{Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: width, Height: -height, Planes: 1, BitCount: 32}}
	procStretchDIBits.Call(hdc, uintptr(x), uintptr(y), uintptr(width), uintptr(height), 0, 0, uintptr(width), uintptr(height), uintptr(unsafe.Pointer(&pixels[0])), uintptr(unsafe.Pointer(&info)), 0, srcCopy)
}

func mixRGB(a, b uint32, t float64) uint32 {
	mix := func(shift uint) uint32 {
		x, y := float64((a>>shift)&255), float64((b>>shift)&255)
		return uint32(x+(y-x)*t+.5) << shift
	}
	return mix(16) | mix(8) | mix(0)
}

func roundFill(hdc uintptr, r rect, radius int32, fill, border uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(fill))
	pen, _, _ := procCreatePen.Call(0, 1, uintptr(border))
	if brush != 0 {
		oldBrush, _, _ := procSelectObject.Call(hdc, brush)
		oldPen, _, _ := procSelectObject.Call(hdc, pen)
		procRoundRect.Call(hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom), uintptr(radius), uintptr(radius))
		procSelectObject.Call(hdc, oldBrush)
		procSelectObject.Call(hdc, oldPen)
		procDeleteObject.Call(brush)
	}
	if pen != 0 {
		procDeleteObject.Call(pen)
	}
}

func fillCircle(hdc uintptr, r rect, color uint32) {
	brush, _, _ := procCreateSolidBrush.Call(uintptr(color))
	if brush == 0 {
		return
	}
	oldBrush, _, _ := procSelectObject.Call(hdc, brush)
	oldPen, _, _ := procSelectObject.Call(hdc, getStockObject(8)) // NULL_PEN
	procEllipse.Call(hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
	procSelectObject.Call(hdc, oldBrush)
	procSelectObject.Call(hdc, oldPen)
	procDeleteObject.Call(brush)
}

func drawTextLine(hdc uintptr, r rect, text string, height int32, weight int32, face string, color uint32, align uintptr) {
	drawChromeTextLine(hdc, r, text, height, weight, face, color, align, 0, 0)
}

func drawChromeTextLine(hdc uintptr, r rect, text string, height int32, weight int32, face string, color uint32, align uintptr, fadeWidth int32, background uint32) {
	if text == "" || r.Right <= r.Left || r.Bottom <= r.Top {
		return
	}
	ptr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	font := makeFont(height, weight, face)
	if font == 0 {
		return
	}
	defer procDeleteObject.Call(font)
	oldFont, _, _ := procSelectObject.Call(hdc, font)
	defer procSelectObject.Call(hdc, oldFont)
	procSetBkMode.Call(hdc, 1) // TRANSPARENT
	procSetTextColor.Call(hdc, uintptr(color))
	flags := align | dtSingleLine | dtVCenter | dtNoPrefix
	drawRect := r
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&drawRect)), flags)

	if fadeWidth > 0 {
		// Measure with the same font and shaping as the drawn line, including fallback glyphs.
		var measured rect
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&measured)), flags|dtCalcRect)
		if measured.Right > r.Right-r.Left {
			r.Left = max(r.Left, r.Right-fadeWidth)
			fadeTextTail(hdc, r, background)
		}
	}
}

func fadeTextTail(hdc uintptr, r rect, background uint32) {
	width := r.Right - r.Left
	mem, _, _ := procCreateCompatibleDC.Call(hdc)
	if mem == 0 {
		return
	}
	defer procDeleteDC.Call(mem)
	// Stretch a single row of premultiplied BGRA pixels over the text line.
	info := bitmapInfo{Header: bitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: width, Height: 1,
		Planes: 1, BitCount: 32,
	}}
	var bits unsafe.Pointer
	bitmap, _, _ := procCreateDIBSection.Call(hdc, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 {
		return
	}
	defer procDeleteObject.Call(bitmap)
	red, green, blue := background&0xff, (background>>8)&0xff, (background>>16)&0xff
	row := unsafe.Slice((*uint32)(bits), width)
	for x := range row {
		alpha := uint32(x+1) * 255 / uint32(width)
		r, g, b := (red*alpha+127)/255, (green*alpha+127)/255, (blue*alpha+127)/255
		row[x] = alpha<<24 | r<<16 | g<<8 | b
	}
	oldBitmap, _, _ := procSelectObject.Call(mem, bitmap)
	defer procSelectObject.Call(mem, oldBitmap)
	const blendFunction = 0x01FF0000 // AC_SRC_OVER, SourceConstantAlpha=255, AC_SRC_ALPHA
	procAlphaBlend.Call(hdc, uintptr(r.Left), uintptr(r.Top), uintptr(width), uintptr(r.Bottom-r.Top), mem, 0, 0, uintptr(width), 1, blendFunction)
}

func makeFont(height int32, weight int32, face string) uintptr {
	facePtr, err := windows.UTF16PtrFromString(face)
	if err != nil {
		return 0
	}
	font, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0, uintptr(weight),
		0, 0, 0, 1, 0, 0, 5, 0, // DEFAULT_CHARSET, CLEARTYPE_QUALITY
		uintptr(unsafe.Pointer(facePtr)),
	)
	return font
}

func getStockObject(index int32) uintptr {
	r, _, _ := procGetStockObject.Call(uintptr(index))
	return r
}

func clipRect(hdc uintptr, r rect) {
	procIntersectClipRect.Call(hdc, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right), uintptr(r.Bottom))
}

func cursorPosition() (int32, int32) {
	var p point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&p)))
	return p.X, p.Y
}

func screenToClient(hwnd uintptr, x, y int32) (int32, int32) {
	p := point{X: x, Y: y}
	procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p)))
	return p.X, p.Y
}

func trackMouseLeave(hwnd uintptr) {
	tme := trackMouseEvent{CbSize: uint32(unsafe.Sizeof(trackMouseEvent{})), DwFlags: tmeLeave, HwndTrack: hwnd}
	procTrackMouseEvent.Call(uintptr(unsafe.Pointer(&tme)))
}

func setHandCursor() {
	h, _, _ := procLoadCursorW.Call(0, idcHand)
	if h != 0 {
		procSetCursor.Call(h)
	}
}

func colorRef(r, g, b uint32) uint32 {
	return (r & 0xff) | ((g & 0xff) << 8) | ((b & 0xff) << 16)
}
