//go:build windows

package mullvad

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var nativeUser32 = windows.NewLazySystemDLL("user32.dll")
var nativeSetParent = nativeUser32.NewProc("SetParent")
var nativeShow = nativeUser32.NewProc("ShowWindow")
var nativeEnable = nativeUser32.NewProc("EnableWindow")
var nativeSetPos = nativeUser32.NewProc("SetWindowPos")
var nativeSetLong = nativeUser32.NewProc("SetWindowLongPtrW")
var nativeGetLong = nativeUser32.NewProc("GetWindowLongPtrW")
var nativeGetParent = nativeUser32.NewProc("GetParent")
var nativeGetThread = nativeUser32.NewProc("GetWindowThreadProcessId")
var nativeGetClass = nativeUser32.NewProc("GetClassNameW")

type Bounds struct{ Left, Top, Right, Bottom int32 }

type nativeSession struct {
	job        windows.Handle
	process    windows.Handle
	hook       uintptr
	callback   uintptr
	parent     uintptr
	hwnd       uintptr
	standalone bool
	attached   bool
	visible    bool
	bounds     Bounds
	pid        uint32
}

func checkProfileAvailable(profile string) error {
	name, err := windows.UTF16PtrFromString(filepath.Join(profile, "parent.lock"))
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	switch err {
	case nil:
		return windows.CloseHandle(handle)
	case windows.ERROR_FILE_NOT_FOUND, windows.ERROR_PATH_NOT_FOUND:
		return nil
	case windows.ERROR_SHARING_VIOLATION:
		return fmt.Errorf("Mullvad 浏览器资料被未退出的进程占用：%w", err)
	default:
		return fmt.Errorf("检查 Mullvad 浏览器资料失败：%w", err)
	}
}

// Gecko obtains parent.lock later during startup. Reserve the profile before
// writing user.js as two simultaneous launches can specify different routes.
func lockInstanceProfile(profile string) (*os.File, error) {
	return openInstanceLease(profile, 0)
}

const instanceLease = ".shanshui-running"

func openInstanceLease(profile string, share uint32) (*os.File, error) {
	path := filepath.Join(profile, instanceLease)
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("无法独占浏览器资料目录：%w", err)
	}
	return os.NewFile(uintptr(h), path), nil
}

func configureProcess(command *exec.Cmd) {
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
}

func newNativeSession(parent uintptr) (*nativeSession, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, err
	}
	limits := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return nil, err
	}
	return &nativeSession{job: job, parent: parent}, nil
}

func (n *nativeSession) track(pid, launcherPID int) error {
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return err
	}
	launcher := process
	if launcherPID != pid {
		launcher, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(launcherPID))
		if err != nil {
			windows.CloseHandle(process)
			return err
		}
		defer windows.CloseHandle(launcher)
	}
	return n.trackProcess(process, pid, launcher)
}

func (n *nativeSession) trackProcess(process windows.Handle, pid int, launcher windows.Handle) error {
	// Own the actual browser process so an unexpected host exit releases the
	// profile lock. Gecko's children retain their own sandbox jobs.
	if err := windows.AssignProcessToJobObject(n.job, process); err != nil {
		windows.CloseHandle(process)
		return fmt.Errorf("管理 Mullvad 浏览器进程失败：%w", err)
	}
	n.process = process
	n.pid = uint32(pid)
	if launcher != process {
		if err := windows.AssignProcessToJobObject(n.job, launcher); err != nil {
			return fmt.Errorf("管理 Mullvad 启动器进程失败：%w", err)
		}
	}
	return nil
}

func (n *nativeSession) claimWindow(hwnd uintptr, pid int, launcher *os.Process, executable string) error {
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return fmt.Errorf("打开 Mullvad 窗口进程 %d 失败：%w", pid, err)
	}
	// Hold both original process objects through window/lineage checks and job
	// assignment. No PID is reopened after the identity check.
	var claimErr error
	err = launcher.WithHandle(func(root uintptr) {
		if claimErr = verifyWindowProcess(hwnd, process, pid, launcher.Pid, executable); claimErr != nil {
			windows.CloseHandle(process)
			return
		}
		launcherHandle := windows.Handle(root)
		if pid == launcher.Pid {
			launcherHandle = process
		}
		claimErr = n.trackProcess(process, pid, launcherHandle)
	})
	if err != nil {
		windows.CloseHandle(process)
		return fmt.Errorf("启动器进程 %d 已无法验证：%w", launcher.Pid, err)
	}
	return claimErr
}

func verifyWindowProcess(hwnd uintptr, process windows.Handle, pid, launcherPID int, executable string) error {
	if owner := mozillaWindowPID(hwnd); owner == 0 || owner != uint32(pid) {
		return fmt.Errorf("Mullvad 窗口句柄与握手进程不匹配（窗口进程 %d，握手进程 %d）", owner, pid)
	}
	if err := traceLaunchProcess(process, uint32(pid), uint32(launcherPID)); err != nil {
		return fmt.Errorf("核验 Mullvad 窗口进程 %d 与启动器 %d 的关系失败：%w", pid, launcherPID, err)
	}
	var image [32768]uint16
	size := uint32(len(image))
	if err := windows.QueryFullProcessImageName(process, 0, &image[0], &size); err != nil {
		return fmt.Errorf("读取 Mullvad 窗口进程的程序路径失败：%w", err)
	}
	actual := filepath.Clean(windows.UTF16ToString(image[:size]))
	if actual != filepath.Clean(executable) {
		want, wantErr := os.Stat(executable)
		got, gotErr := os.Stat(actual)
		if wantErr != nil || gotErr != nil || !os.SameFile(want, got) {
			return fmt.Errorf("Mullvad 窗口进程 %d 使用的程序与本次已校验的组件不同", pid)
		}
	}
	return nil
}

func mozillaWindowPID(hwnd uintptr) uint32 {
	var class [128]uint16
	nativeGetClass.Call(hwnd, uintptr(unsafe.Pointer(&class[0])), uintptr(len(class)))
	if windows.UTF16ToString(class[:]) != "MozillaWindowClass" {
		return 0
	}
	var pid uint32
	nativeGetThread.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return pid
}

func (n *nativeSession) owns(hwnd uintptr) bool {
	return n.pid != 0 && mozillaWindowPID(hwnd) == n.pid
}

func (n *nativeSession) prepareWindow(hwnd uintptr) error {
	if !n.owns(hwnd) {
		return fmt.Errorf("未找到 Mullvad Browser 窗口")
	}
	n.hwnd = hwnd
	// Keep the blank top-level window cloaked. Attaching it joins Win32 input
	// queues, so do that only when a real foreground document will be shown.
	nativeEnable.Call(hwnd, 0)
	nativeShow.Call(hwnd, 0)
	// Size the cloaked client without the standalone title bar or resize frame.
	frame, _, _ := nativeGetLong.Call(hwnd, ^uintptr(15))
	nativeSetLong.Call(hwnd, ^uintptr(15), frame&^uintptr(0x00C40000))
	style, _, _ := nativeGetLong.Call(hwnd, windowExStyle)
	nativeSetLong.Call(hwnd, windowExStyle, (style&^windowExAppWindow)|startupWindowStyles)
	startupSetAlpha.Call(hwnd, 0, 0, layeredWindowAlpha)
	return nil
}

// The startup watcher keeps the window cloaked until its chrome is ready. In
// standalone mode retain Gecko's original caption, resize frame and parent.
func (n *nativeSession) prepareStandalone(hwnd uintptr) error {
	if !n.owns(hwnd) || n.parent != 0 {
		return fmt.Errorf("独立 Gecko 窗口与浏览器实例不匹配")
	}
	style, _, _ := nativeGetLong.Call(hwnd, ^uintptr(15))
	const wsChild = 0x40000000
	if style&wsChild != 0 {
		return fmt.Errorf("Gecko 返回了子窗口，无法启动独立浏览器")
	}
	n.hwnd, n.standalone = hwnd, true
	nativeShow.Call(hwnd, 0)
	nativeEnable.Call(hwnd, 0)
	return nil
}

// PresentWindow is called after the first local home page and policies are
// installed. Subsequent presentations preserve normal/maximized placement.
func (s *Session) PresentWindow() error {
	n := s.native
	if n == nil || !n.standalone || n.hwnd == 0 || !n.owns(n.hwnd) || s.ctx.Err() != nil {
		return fmt.Errorf("独立浏览器窗口已关闭")
	}
	if !n.visible {
		extended, _, _ := nativeGetLong.Call(n.hwnd, windowExStyle)
		nativeSetLong.Call(n.hwnd, windowExStyle, extended&^startupWindowStyles|windowExAppWindow)
		nativeSetPos.Call(n.hwnd, 0, 0, 0, 0, 0, 0x37) // refresh the frame without moving or activating it
		nativeEnable.Call(n.hwnd, 1)
	}
	show := uintptr(5) // SW_SHOW retains a maximized window
	if iconic, _, _ := nativeUser32.NewProc("IsIconic").Call(n.hwnd); iconic != 0 {
		show = 9 // SW_RESTORE
	}
	nativeShow.Call(n.hwnd, show)
	nativeUser32.NewProc("SetForegroundWindow").Call(n.hwnd)
	n.visible = true
	return nil
}

func (s *Session) HideWindow() {
	if n := s.native; n != nil && n.standalone && n.owns(n.hwnd) {
		nativeShow.Call(n.hwnd, 0)
		n.visible = false
	}
}

func (s *Session) WindowHandle() uintptr {
	if s.native == nil {
		return 0
	}
	return s.native.hwnd
}

func (n *nativeSession) attach() error {
	nativeShow.Call(n.hwnd, 0)
	style, _, _ := nativeGetLong.Call(n.hwnd, ^uintptr(15))
	nativeSetLong.Call(n.hwnd, ^uintptr(15), (style&^uintptr(0x80C40000))|0x46000000)
	extended, _, _ := nativeGetLong.Call(n.hwnd, ^uintptr(19))
	nativeSetLong.Call(n.hwnd, ^uintptr(19), extended&^uintptr(0x00040300|startupWindowStyles))
	nativeSetParent.Call(n.hwnd, n.parent)
	parent, _, _ := nativeGetParent.Call(n.hwnd)
	if parent != n.parent {
		return fmt.Errorf("嵌入 Mullvad Browser 窗口失败")
	}
	nativeSetPos.Call(n.hwnd, 0, 0, 0, 0, 0, 0x37)
	n.attached = true
	n.applyBounds(n.bounds)
	return nil
}

func (n *nativeSession) close() {
	if n.hook != 0 {
		nativeUser32.NewProc("UnhookWinEvent").Call(n.hook)
		n.hook = 0
	}
	if n.process != 0 {
		if !n.exited() {
			_ = windows.TerminateProcess(n.process, 1)
		}
		windows.CloseHandle(n.process)
		n.process = 0
	}
	if n.job != 0 {
		windows.CloseHandle(n.job)
		n.job = 0
	}
	n.hwnd, n.pid = 0, 0
}

func (s *Session) SetBounds(bounds Bounds) {
	n := s.native
	if n.standalone || n.bounds == bounds {
		return
	}
	n.applyBounds(bounds)
}
func (n *nativeSession) applyBounds(bounds Bounds) {
	flags := uintptr(0x14) // SWP_NOZORDER | SWP_NOACTIVATE
	if !n.attached {
		flags |= 0x22
	} // SWP_NOMOVE | SWP_FRAMECHANGED: prepare the real viewport without joining input queues.
	if moved, _, _ := nativeSetPos.Call(n.hwnd, 0, uintptr(bounds.Left), uintptr(bounds.Top), uintptr(bounds.Right-bounds.Left), uintptr(bounds.Bottom-bounds.Top), flags); moved != 0 {
		n.bounds = bounds
	}
}

func (s *Session) Show(id string, visible bool) error {
	if s.native.standalone {
		return fmt.Errorf("独立浏览器窗口由 Gecko 管理标签显示")
	}
	if !visible && s.active != id {
		return nil
	}
	if visible {
		if !s.native.attached {
			if err := s.native.attach(); err != nil {
				return err
			}
		}
		s.active = id
	}
	if s.native.visible == visible {
		return nil
	}
	s.native.visible = visible
	show := uintptr(0)
	if visible {
		nativeEnable.Call(s.native.hwnd, 1)
		show = 4 // SW_SHOWNOACTIVATE
	} else {
		nativeEnable.Call(s.native.hwnd, 0)
	}
	nativeShow.Call(s.native.hwnd, show)
	return nil
}

func (s *Session) Focus() {
	nativeUser32.NewProc("SendMessageW").Call(s.native.hwnd, 6, 1, 0)
	nativeUser32.NewProc("SetFocus").Call(s.native.hwnd)
}

func (s *Session) Activate(active bool) {
	state := uintptr(0)
	if active {
		state = 1
	}
	nativeUser32.NewProc("SendMessageW").Call(s.native.hwnd, 6, state, 0)
}

// InstallWindowHook runs on the application's pumping UI thread.
func (s *Session) InstallWindowHook() {
	n := s.native
	if n.standalone || n.hook != 0 {
		return
	}
	if n.callback == 0 {
		n.callback = syscall.NewCallback(func(_ uintptr, _ uint32, hwnd uintptr, object, child int32, _ uint32, _ uint32) uintptr {
			if object == 0 && child == 0 && n.owns(hwnd) && (hwnd != n.hwnd || !n.visible) {
				nativeShow.Call(hwnd, 0)
			}
			return 0
		})
	}
	var pid uint32
	nativeGetThread.Call(s.native.hwnd, uintptr(unsafe.Pointer(&pid)))
	s.native.hook, _, _ = nativeUser32.NewProc("SetWinEventHook").Call(0x8002, 0x8002, 0, s.native.callback, uintptr(pid), 0, 0)
}

func (n *nativeSession) exited() bool {
	if n.process == 0 {
		return true
	}
	status, _ := windows.WaitForSingleObject(n.process, 0)
	return status == windows.WAIT_OBJECT_0
}

func (n *nativeSession) requestClose() {
	if n.hwnd != 0 {
		nativeUser32.NewProc("PostMessageW").Call(n.hwnd, 0x10, 0, 0)
	}
}

func (n *nativeSession) hasProcess() bool { return n.process != 0 }
