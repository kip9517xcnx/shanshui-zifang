//go:build windows

package browserhost

import (
	"crypto/sha1"
	"encoding/hex"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"golang.org/x/sys/windows"
)

const (
	wmSetIcon = 0x0080
	iconSmall = 0
	iconBig   = 1

	iconSizeSmall = 16
	iconSizeBig   = 32
)

type iconBitmapInfoHeader struct {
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

type iconBitmapInfo struct {
	Header iconBitmapInfoHeader
	Colors [1]uint32
}

type iconInfo struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

var (
	shell32                                = windows.NewLazySystemDLL("shell32.dll")
	procSetCurrentProcessExplicitAppUserID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procIconCreateDIBSection               = gdi32.NewProc("CreateDIBSection")
	procCreateBitmap                       = gdi32.NewProc("CreateBitmap")
	procCreateIconIndirect                 = user32.NewProc("CreateIconIndirect")
	procDestroyIcon                        = user32.NewProc("DestroyIcon")
	procSendIconMessage                    = user32.NewProc("SendMessageTimeoutW")
)

func taskbarAppID(tunnelID string) string {
	sum := sha1.Sum([]byte("shanshui-browser:" + tunnelID))
	return "ShanShui.Browser." + hex.EncodeToString(sum[:8])
}

func setTaskbarIdentity(tunnelID string) {
	if tunnelID == "" {
		return
	}
	ptr, err := windows.UTF16PtrFromString(taskbarAppID(tunnelID))
	if err != nil {
		return
	}
	procSetCurrentProcessExplicitAppUserID.Call(uintptr(unsafe.Pointer(ptr)))
}

func taskbarLabel(name string) string { return browseridentity.IconLabel(name) }

func taskbarColor(tunnelID string) uint32 {
	c := browseridentity.IconColor(tunnelID)
	return colorRef(uint32(c.R), uint32(c.G), uint32(c.B))
}

func applyTaskbarIcons(hwnd uintptr, tunnelID, name string) (uintptr, uintptr) {
	if hwnd == 0 {
		return 0, 0
	}
	color := taskbarColor(tunnelID)
	label := taskbarLabel(name)
	small := createTaskbarIcon(iconSizeSmall, color, label)
	large := createTaskbarIcon(iconSizeBig, color, label)
	// Gecko owns its window on another thread. Bound the wait for a busy window.
	const abortIfHung = 0x0002
	if small != 0 {
		procSendIconMessage.Call(hwnd, wmSetIcon, iconSmall, small, abortIfHung, 1000, 0)
	}
	if large != 0 {
		procSendIconMessage.Call(hwnd, wmSetIcon, iconBig, large, abortIfHung, 1000, 0)
	}
	return small, large
}

func destroyTaskbarIcon(icon uintptr) {
	if icon != 0 {
		procDestroyIcon.Call(icon)
	}
}

func createTaskbarIcon(size int32, background uint32, label string) uintptr {
	if size <= 0 {
		return 0
	}
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		return 0
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		return 0
	}
	defer procDeleteDC.Call(mem)

	info := iconBitmapInfo{Header: iconBitmapInfoHeader{
		Size:  uint32(unsafe.Sizeof(iconBitmapInfoHeader{})),
		Width: size, Height: -size, Planes: 1, BitCount: 32, Compression: 0,
	}}
	var bits unsafe.Pointer
	bitmap, _, _ := procIconCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		return 0
	}
	defer procDeleteObject.Call(bitmap)
	oldBitmap, _, _ := procSelectObject.Call(mem, bitmap)
	defer procSelectObject.Call(mem, oldBitmap)

	// GDI does not write an alpha channel. Use magenta as a transparency
	// sentinel, then convert it to alpha after drawing.
	pixels := unsafe.Slice((*byte)(bits), int(size)*int(size)*4)
	for i := 0; i < len(pixels); i += 4 {
		pixels[i] = 0xFF   // B
		pixels[i+1] = 0x00 // G
		pixels[i+2] = 0xFF // R
		pixels[i+3] = 0x00
	}
	roundFill(mem, rect{Left: 1, Top: 1, Right: size - 1, Bottom: size - 1}, size/6, background, background)

	font := makeTaskbarFont(size)
	if font != 0 {
		oldFont, _, _ := procSelectObject.Call(mem, font)
		procSetBkMode.Call(mem, 1) // TRANSPARENT
		procSetTextColor.Call(mem, uintptr(colorRef(255, 255, 255)))
		textRect := rect{Left: 0, Top: 0, Right: size, Bottom: size}
		ptr, err := windows.UTF16PtrFromString(label)
		if err == nil {
			procDrawTextW.Call(mem, uintptr(unsafe.Pointer(ptr)), ^uintptr(0), uintptr(unsafe.Pointer(&textRect)), dtCenter|dtVCenter|dtSingleLine|dtNoPrefix)
		}
		procSelectObject.Call(mem, oldFont)
		procDeleteObject.Call(font)
	}

	for i := 0; i < len(pixels); i += 4 {
		if pixels[i] == 0xFF && pixels[i+1] == 0x00 && pixels[i+2] == 0xFF {
			pixels[i+3] = 0x00
		} else {
			pixels[i+3] = 0xFF
		}
	}

	rowBytes := ((int(size) + 31) / 32) * 4
	maskBits := make([]byte, rowBytes*int(size))
	mask, _, _ := procCreateBitmap.Call(uintptr(size), uintptr(size), 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	if mask == 0 {
		return 0
	}
	defer procDeleteObject.Call(mask)
	iconInfo := iconInfo{FIcon: 1, HbmMask: mask, HbmColor: bitmap}
	icon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&iconInfo)))
	return icon
}

func makeTaskbarFont(size int32) uintptr {
	face, err := windows.UTF16PtrFromString("Microsoft YaHei UI")
	if err != nil {
		return 0
	}
	height := -int32(float64(size) * 0.62)
	if height > -8 {
		height = -8
	}
	// NONANTIALIASED_QUALITY keeps the sentinel color from blending into
	// antialiased text fringes.
	font, _, _ := procCreateFontW.Call(
		uintptr(height), 0, 0, 0, 700,
		0, 0, 0, 1, 0, 0, 1, 0,
		uintptr(unsafe.Pointer(face)),
	)
	return font
}
