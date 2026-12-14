package mullvad

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

type desktopHello struct {
	Type, Handle, Context, Error string
	PID                          int
}

func decodeDesktopHello(msg []byte) (desktopHello, uintptr, error) {
	var hello desktopHello
	if err := json.Unmarshal(msg, &hello); err != nil {
		return hello, 0, fmt.Errorf("Mullvad 窗口握手格式无效：%w", err)
	}
	if hello.Type == "desktop.error" {
		return hello, 0, fmt.Errorf("Mullvad 窗口初始化失败：%s", hello.Error)
	}
	if hello.Type != "desktop.hello" {
		return hello, 0, errors.New("Mullvad 首条消息缺少窗口握手标识")
	}
	handle, err := strconv.ParseUint(hello.Handle, 0, strconv.IntSize)
	if err != nil || handle == 0 {
		return hello, 0, errors.New("Mullvad 窗口握手返回了无效的窗口句柄")
	}
	if hello.Context == "" {
		return hello, 0, errors.New("Mullvad 窗口握手缺少初始标签标识")
	}
	if hello.PID <= 0 || uint64(hello.PID) > 0xffffffff {
		return hello, 0, errors.New("Mullvad 窗口握手返回了无效的进程号")
	}
	return hello, uintptr(handle), nil
}

// Start opens a normal interactive browser. The browser connects back once to
// its host. The desktop module accepts only the fixed tab and policy operations.
func Start(ctx context.Context, opts Options) (_ *Session, err error) {
	var lease *os.File
	if opts.Standalone {
		if err := bindInstanceProfile(opts); err != nil {
			return nil, err
		}
		lease, err = lockInstanceProfile(opts.ProfileDir)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				_ = lease.Close()
			}
		}()
	}
	if err := checkProfileAvailable(opts.ProfileDir); err != nil {
		return nil, err
	}
	if err := prepareProfile(opts); err != nil {
		return nil, err
	}
	life, cancel := context.WithCancel(context.Background())
	s := &Session{ctx: life, cancel: cancel, eventWake: opts.EventWake, pending: map[uint64]chan response{}, parents: map[string]string{}}
	var stopHiding func()
	var firstWindow <-chan uintptr
	var startupConn *websocket.Conn
	defer func() {
		if err != nil {
			// A peer becomes a control channel only after its window is verified.
			// Before that point cleanup can close the socket but cannot issue app.close.
			if startupConn != nil {
				_ = startupConn.CloseNow()
			}
			// The first window and cancellation can become ready in the same select.
			if s.native != nil && !s.native.hasProcess() {
				select {
				case hwnd := <-firstWindow:
					_ = s.native.claimWindow(hwnd, int(mozillaWindowPID(hwnd)), s.command.Process, s.command.Path)
				default:
				}
			}
			s.Close()
		}
		if stopHiding != nil {
			stopHiding()
		}
	}()
	s.native, err = newNativeSession(opts.Parent)
	if err != nil {
		return nil, err
	}
	s.verified, err = mullvadruntime.VerifyBrowser(filepath.Dir(opts.Executable))
	if err != nil {
		return nil, err
	}
	s.desktop, err = prepareDesktopApp(s.verified.Directory, filepath.Dir(opts.ProfileDir))
	if err != nil {
		return nil, fmt.Errorf("准备浏览器窗口组件失败：%w", err)
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	token := rand.Text()
	received := make(chan *websocket.Conn)
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if r.URL.Path != "/"+token || (origin != "" && origin != "null" && origin != "chrome://browser") {
			http.NotFound(w, r)
			return
		}
		conn, e := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if e != nil {
			return
		}
		select {
		case received <- conn:
		case <-ctx.Done():
			conn.CloseNow()
		case <-life.Done():
			conn.CloseNow()
		}
	})}
	go server.Serve(listener)
	defer server.Close()
	// Keep the Windows launcher alive until track has assigned it and the browser to the job.
	// This runtime is managed by ShanShui. Skip Gecko's startup processing of
	// staged updates, which runs before desktop-window policy initialization.
	args := []string{"-app", filepath.Join(s.desktop.Directory, "application.ini"), "--first-startup", "-wait-for-browser", "--no-remote", "--profile", opts.ProfileDir, "about:blank"}
	s.command = exec.Command(filepath.Join(s.verified.Directory, "mullvadbrowser.exe"), args...)
	s.command.Dir = s.verified.Directory
	if opts.Standalone {
		s.command.Env, err = instanceEnvironment(opts.ProfileDir)
		if err != nil {
			return nil, err
		}
		s.command.Env = append(s.command.Env, "SHANSHUI_STANDALONE=1")
	} else {
		s.command.Env = browserEnvironment()
	}
	s.command.Env = append(s.command.Env, "SHANSHUI_DESKTOP_SOCKET=ws://"+listener.Addr().String()+"/"+token)
	s.command.Stderr = os.Stderr
	configureProcess(s.command)
	// Verification may outlive the window that requested this kernel.
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = s.command.Start(); err != nil {
		return nil, err
	}
	stopHiding, firstWindow = watchStartupWindows(s.command.Process)
	commandDone := make(chan struct{})
	s.commandDone = commandDone
	handshake, stopHandshake := context.WithCancelCause(ctx)
	defer stopHandshake(nil)
	go func() {
		defer close(commandDone)
		err := s.command.Wait()
		if err != nil {
			stopHandshake(fmt.Errorf("Mullvad 启动器在窗口握手期间退出：%w", err))
		} else {
			stopHandshake(errors.New("Mullvad 启动器在窗口握手期间退出"))
		}
	}()
	select {
	case startupConn = <-received:
	case <-handshake.Done():
		return nil, fmt.Errorf("等待 Mullvad 浏览器窗口失败：%w", context.Cause(handshake))
	}
	_ = server.Close()
	startupConn.SetReadLimit(1 << 20)
	_, msg, err := startupConn.Read(handshake)
	if err != nil {
		if cause := context.Cause(handshake); cause != nil {
			err = cause
		}
		return nil, fmt.Errorf("读取 Mullvad 窗口握手失败：%w", err)
	}
	hello, hwnd, err := decodeDesktopHello(msg)
	if err != nil {
		return nil, err
	}
	if err = s.native.claimWindow(hwnd, hello.PID, s.command.Process, s.command.Path); err != nil {
		return nil, err
	}
	if opts.Standalone {
		err = s.native.prepareStandalone(hwnd)
	} else {
		err = s.native.prepareWindow(hwnd)
	}
	if err != nil {
		return nil, err
	}
	s.conn, startupConn = startupConn, nil
	stopHiding()
	s.active = hello.Context
	s.parents[s.active] = ""
	go s.read()
	if err = s.Call(ctx, "initialize", map[string]any{
		"keepLogin": opts.KeepLogin, "shortcuts": opts.Shortcuts, "timeZone": opts.TimeZone,
		"standalone": opts.Standalone, "instanceID": opts.InstanceID, "taskbarID": opts.TaskbarID,
	}, nil); err != nil {
		return nil, err
	}
	s.profileLease = lease
	return s, nil
}

// The directory supplied by the launcher is already scoped to this profile.
// Bind it on first standalone use, including an existing embedded profile.
// A concurrent erroneous reuse by another instance cannot overwrite its owner.
func bindInstanceProfile(opts Options) error {
	if opts.Parent != 0 || strings.TrimSpace(opts.InstanceID) == "" || !filepath.IsAbs(opts.ProfileDir) {
		return errors.New("独立浏览器缺少有效的实例身份或专属资料目录")
	}
	host, port, err := net.SplitHostPort(opts.ProxyAddr)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 || !net.ParseIP(host).IsLoopback() {
		return errors.New("独立浏览器需要实例专属的本机代理端口")
	}
	if err := os.MkdirAll(opts.ProfileDir, 0700); err != nil {
		return err
	}
	if err := atomicfile.CreateOrVerify(filepath.Join(opts.ProfileDir, instanceMarker), []byte(instanceMarkerValue(opts.InstanceID))); err != nil {
		return fmt.Errorf("无法核对独立浏览器的资料目录归属：%w", err)
	}
	return nil
}

const instanceMarker = ".shanshui-instance"

func instanceMarkerValue(id string) string { return fmt.Sprintf("%x\n", sha256.Sum256([]byte(id))) }

func (s *Session) Interactive() bool { return s != nil && s.desktop != nil }

// Start the independent browser with Windows installation settings and its
// own writable directories. The management process may have credentials,
// diagnostic output paths, or browser overrides in its environment.
func instanceEnvironment(profile string) ([]string, error) {
	root := filepath.Join(profile, "shanshui-runtime")
	roaming, local, temp := filepath.Join(root, "roaming"), filepath.Join(root, "local"), filepath.Join(root, "temp")
	for _, dir := range []string{roaming, local, temp} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
	}
	env := []string{"APPDATA=" + roaming, "LOCALAPPDATA=" + local, "TMP=" + temp, "TEMP=" + temp,
		"HOME=" + root, "USERPROFILE=" + root}
	for _, name := range []string{"SystemRoot", "WINDIR", "SystemDrive", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432", "CommonProgramFiles", "CommonProgramFiles(x86)", "CommonProgramW6432", "PROCESSOR_ARCHITECTURE", "PROCESSOR_ARCHITEW6432", "NUMBER_OF_PROCESSORS"} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	if windowsDir := os.Getenv("SystemRoot"); windowsDir != "" {
		env = append(env, "PATH="+filepath.Join(windowsDir, "System32")+";"+windowsDir)
	}
	return env, nil
}
