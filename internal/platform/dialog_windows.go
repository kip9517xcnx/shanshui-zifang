//go:build windows

package platform

import (
	"log"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ShowFatalError is used only for startup failures where the UI cannot be
// created (for example, a missing WebView2 Runtime). In test mode it logs
// instead of blocking on a modal dialog.
func ShowFatalError(title, message string) {
	if os.Getenv("SHANSHUI_TEST") == "1" {
		log.Printf("fatal: %s: %s", title, message)
		return
	}
	titlePtr, _ := windows.UTF16PtrFromString(title)
	messagePtr, _ := windows.UTF16PtrFromString(message)
	user32 := windows.NewLazySystemDLL("user32.dll")
	messageBox := user32.NewProc("MessageBoxW")
	const mbOK = 0x00000000
	const mbIconError = 0x00000010
	_, _, _ = messageBox.Call(0, uintptr(unsafe.Pointer(messagePtr)), uintptr(unsafe.Pointer(titlePtr)), mbOK|mbIconError)
}
