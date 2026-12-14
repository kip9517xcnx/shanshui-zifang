//go:build !windows

package mullvad

import (
	"errors"
	"os"
	"os/exec"
)

type Bounds struct{ Left, Top, Right, Bottom int32 }
type nativeSession struct{}

func checkProfileAvailable(string) error { return nil }
func lockInstanceProfile(string) (*os.File, error) {
	return nil, errors.New("独立浏览器需要 Windows")
}
func configureProcess(*exec.Cmd)               {}
func concealStartupWindows(*os.Process) func() { return func() {} }
func newNativeSession(uintptr) (*nativeSession, error) {
	return nil, errors.New("Mullvad 嵌入宿主需要 Windows")
}
func (*nativeSession) track(int, int) error        { return nil }
func (*nativeSession) prepareWindow(uintptr) error { return nil }
func (*nativeSession) prepareStandalone(uintptr) error {
	return errors.New("独立浏览器需要 Windows")
}
func (*Session) PresentWindow() error    { return errors.New("独立浏览器需要 Windows") }
func (*Session) HideWindow()             {}
func (*Session) WindowHandle() uintptr   { return 0 }
func (*nativeSession) close()            {}
func (*Session) SetBounds(Bounds)        {}
func (*Session) Show(string, bool) error { return nil }
func (*Session) Focus()                  {}
func (*Session) Activate(bool)           {}

func (*Session) InstallWindowHook() {}

func (*nativeSession) exited() bool { return true }

func mozillaWindowPID(uintptr) uint32 { return 0 }
func (*nativeSession) claimWindow(uintptr, int, *os.Process, string) error {
	return errors.New("Mullvad 嵌入宿主需要 Windows")
}
func (*nativeSession) requestClose() {}

func watchStartupWindows(*os.Process) (func(), <-chan uintptr) { return func() {}, nil }

func (*nativeSession) hasProcess() bool { return false }
