//go:build windows

package platform

import (
	"syscall"
	"unsafe"
)

var (
	user32FindWindow      = syscall.NewLazyDLL("user32.dll").NewProc("FindWindowW")
	user32ShowWindow      = syscall.NewLazyDLL("user32.dll").NewProc("ShowWindow")
	user32SetForeground   = syscall.NewLazyDLL("user32.dll").NewProc("SetForegroundWindow")
	user32IsWindowVisible = syscall.NewLazyDLL("user32.dll").NewProc("IsWindowVisible")
)

const swRestore = 9

// ActivateExistingWindow finds an existing top-level window by title and
// restores/focuses it. Used when a second instance starts while the main
// window is hidden to a tray icon that may be in the notification overflow.
func ActivateExistingWindow(title string) bool {
	titlePtr, err := syscall.UTF16PtrFromString(title)
	if err != nil {
		return false
	}
	hwnd, _, _ := user32FindWindow.Call(0, uintptr(unsafe.Pointer(titlePtr)))
	if hwnd == 0 {
		return false
	}
	user32ShowWindow.Call(hwnd, swRestore)
	user32SetForeground.Call(hwnd)
	visible, _, _ := user32IsWindowVisible.Call(hwnd)
	return visible != 0
}
