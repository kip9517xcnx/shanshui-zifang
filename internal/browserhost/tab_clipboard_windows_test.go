//go:build windows

package browserhost

import (
	"os"
	"os/exec"
	"runtime"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A clipboard belongs to a window station. A separate desktop on WinSta0
// still shares the user's clipboard, so switch a test subprocess to a new
// noninteractive window station before performing any clipboard operations.
func TestTabCopyAddressPrivateClipboard(t *testing.T) {
	const child = "SHANSHUI_CLIPBOARD_STATION_CHILD"
	if os.Getenv(child) != "1" {
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestTabCopyAddressPrivateClipboard$")
		cmd.Env = append(os.Environ(), child+"=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	original, _, _ := user32.NewProc("GetProcessWindowStation").Call()
	station, _, err := user32.NewProc("CreateWindowStationW").Call(0, 0, 0x000F037F, 0)
	if station == 0 || station == original {
		t.Fatal("create private window station", err)
	}
	defer user32.NewProc("CloseWindowStation").Call(station)
	setStation := user32.NewProc("SetProcessWindowStation")
	if ok, _, err := setStation.Call(station); ok == 0 {
		t.Fatal("select private window station", err)
	}
	defer setStation.Call(original)
	threadDesk, _, _ := user32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	name := windows.StringToUTF16Ptr("BrowserTabClipboard")
	desk, _, err := user32.NewProc("CreateDesktopW").Call(uintptr(unsafe.Pointer(name)), 0, 0, 0, 0x01ff, 0)
	if desk == 0 {
		t.Fatal("create private desktop", err)
	}
	defer user32.NewProc("CloseDesktop").Call(desk)
	setDesk := user32.NewProc("SetThreadDesktop")
	if ok, _, err := setDesk.Call(desk); ok == 0 {
		t.Fatal("select private desktop", err)
	}
	defer setDesk.Call(threadDesk)
	class := windows.StringToUTF16Ptr("STATIC")
	hwnd, _, err := procCreateWindowExW.Call(0, uintptr(unsafe.Pointer(class)), 0, 0, 0, 0, 0, 0, 0, 0, 0, 0)
	if hwnd == 0 {
		t.Fatal("create clipboard owner", err)
	}
	defer procDestroyWindow.Call(hwnd)
	want := "https://example.invalid/山水#笔记"
	if err := copyTextToClipboard(hwnd, want); err != nil {
		t.Fatal(err)
	}
	if owner, _, _ := user32.NewProc("GetClipboardOwner").Call(); owner != hwnd {
		t.Fatal("clipboard owner differs from source browser")
	}
	if ok, _, err := procOpenClipboard.Call(hwnd); ok == 0 {
		t.Fatal("open private clipboard", err)
	}
	defer procCloseClipboard.Call()
	handle, _, err := user32.NewProc("GetClipboardData").Call(cfUnicodeText)
	if handle == 0 {
		t.Fatal("read clipboard data", err)
	}
	ptr, _, err := procGlobalLock.Call(handle)
	if ptr == 0 {
		t.Fatal(err)
	}
	defer procGlobalUnlock.Call(handle)
	if got := windows.UTF16PtrToString((*uint16)(unsafe.Pointer(ptr))); got != want {
		t.Fatalf("clipboard value %q", got)
	}
}
