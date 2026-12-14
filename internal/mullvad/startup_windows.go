//go:build windows

package mullvad

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowExStyle       = ^uintptr(19) // GWL_EXSTYLE
	windowExAppWindow   = 0x00040000
	startupWindowStyles = 0x08080080 // WS_EX_NOACTIVATE | WS_EX_LAYERED | WS_EX_TOOLWINDOW
	layeredWindowAlpha  = 2          // LWA_ALPHA
)

var startupEnumWindows = nativeUser32.NewProc("EnumWindows")
var startupSetAlpha = nativeUser32.NewProc("SetLayeredWindowAttributes")
var startupHideCallback = syscall.NewCallback(hideStartupWindow)

// Keep Gecko off the taskbar until its verified window is ready to embed. The
// first browser PID is reported early so cancellation also releases the profile.
func concealStartupWindows(launcher *os.Process) func() {
	stop, _ := watchStartupWindows(launcher)
	return stop
}

type startupScan struct {
	launcher *os.Process
	first    uintptr
}

func watchStartupWindows(launcher *os.Process) (func(), <-chan uintptr) {
	stop, stopped := make(chan struct{}), make(chan struct{})
	found := make(chan uintptr, 1)
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		scan := startupScan{launcher: launcher}
		reported := false
		for {
			startupEnumWindows.Call(startupHideCallback, uintptr(unsafe.Pointer(&scan)))
			if !reported && scan.first != 0 {
				found <- scan.first
				reported = true
			}
			select {
			case <-stop:
				return
			case <-ticker.C:
			}
		}
	}()
	return sync.OnceFunc(func() { close(stop); <-stopped }), found
}

func hideStartupWindow(hwnd uintptr, scan *startupScan) uintptr {
	pid := mozillaWindowPID(hwnd)
	if pid == 0 {
		return 1
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 1
	}
	defer windows.CloseHandle(process)
	if err := verifyLaunchProcess(process, pid, scan.launcher); err != nil {
		return 1
	}
	if scan.first == 0 {
		scan.first = hwnd
	}
	style, _, _ := nativeGetLong.Call(hwnd, windowExStyle)
	if style&startupWindowStyles != startupWindowStyles {
		nativeEnable.Call(hwnd, 0)
		nativeSetLong.Call(hwnd, windowExStyle, (style&^windowExAppWindow)|startupWindowStyles)
		startupSetAlpha.Call(hwnd, 0, 0, layeredWindowAlpha)
	}
	return 1
}

// WithHandle pins the original launcher object, including its PID, for the
// entire comparison. An exited intermediary is accepted only while Windows
// can still supply its original process object and creation time.
func verifyLaunchProcess(process windows.Handle, pid uint32, launcher *os.Process) error {
	var chainErr error
	err := launcher.WithHandle(func(_ uintptr) {
		chainErr = traceLaunchProcess(process, pid, uint32(launcher.Pid))
	})
	if err != nil {
		return fmt.Errorf("启动器进程 %d 已无法验证：%w", launcher.Pid, err)
	}
	return chainErr
}

func traceLaunchProcess(process windows.Handle, pid, launcher uint32) error {
	var childTime uint64
	for depth := 0; depth < 64; depth++ {
		var created, ended, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(process, &created, &ended, &kernel, &user); err != nil {
			return fmt.Errorf("读取进程 %d 的创建时间失败：%w", pid, err)
		}
		birth := uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime)
		if depth > 0 && birth > childTime {
			return fmt.Errorf("父进程号 %d 已被重新使用", pid)
		}
		if pid == launcher {
			return nil
		}
		var info windows.PROCESS_BASIC_INFORMATION
		if err := windows.NtQueryInformationProcess(process, windows.ProcessBasicInformation, unsafe.Pointer(&info), uint32(unsafe.Sizeof(info)), nil); err != nil {
			return fmt.Errorf("读取进程 %d 的父进程失败：%w", pid, err)
		}
		parent := uint32(info.InheritedFromUniqueProcessId)
		if parent == 0 || parent == pid {
			break
		}
		next, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, parent)
		if err != nil {
			return fmt.Errorf("无法核验进程 %d 的父进程 %d：%w", pid, parent, err)
		}
		defer windows.CloseHandle(next)
		process, pid, childTime = next, parent, birth
	}
	return fmt.Errorf("进程不属于本次启动器 %d", launcher)
}
