// Package mullvad owns the Gecko browser process and its desktop window.
package mullvad

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

type Options struct {
	Standalone  bool            // Gecko owns the top-level desktop window for this instance.
	InstanceID  string          // Browser configuration ID, independent of the network route.
	TaskbarID   string          // Windows taskbar group for this browser instance.
	EventWake   chan<- struct{} // Buffered wake-up for the owning control loop.
	TimeZone    string
	Executable  string
	ProfileDir  string
	ProxyAddr   string
	KeepLogin   bool
	Parent      uintptr
	Shortcuts   []Shortcut
	controlPort int
}

type Event struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type response struct {
	Method  string          `json:"method"`
	ID      uint64          `json:"id"`
	Type    string          `json:"type"`
	Result  json.RawMessage `json:"result"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

type Session struct {
	conn                 *websocket.Conn
	driver               *driver
	ctx                  context.Context
	cancel               context.CancelFunc
	command              *exec.Cmd
	commandDone          <-chan struct{}
	verified             *mullvadruntime.VerifiedRuntime
	native               *nativeSession
	profileLease         *os.File
	desktop              *mullvadruntime.VerifiedRuntime
	sequence             atomic.Uint64
	mu                   sync.Mutex
	pending              map[uint64]chan response
	events               []Event
	eventWake            chan<- struct{}
	parents              map[string]string
	chromeContext        string
	active               string
	closed               bool
	pump                 func()
	lastManagement       time.Time
	navigationAppearance NavigationAppearance
}

func Executable(base string) (string, error) {
	directory := mullvadruntime.Directory(base)
	name := filepath.Join(directory, "mullvadbrowser.exe")
	if _, err := os.Stat(name); err != nil {
		return "", fmt.Errorf("Mullvad Browser 组件缺失，请在山水主窗口准备浏览器组件：%w", err)
	}
	return name, nil
}

// StartAutomation is reserved for the explicit WebDriver integration test harness.
func StartAutomation(ctx context.Context, opts Options) (*Session, error) {
	if err := checkProfileAvailable(opts.ProfileDir); err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	control, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	opts.controlPort = control.Addr().(*net.TCPAddr).Port
	control.Close()
	if err := prepareProfile(opts); err != nil {
		return nil, err
	}
	lifetime, cancel := context.WithCancel(context.Background())
	s := &Session{ctx: lifetime, cancel: cancel, pending: map[uint64]chan response{}, parents: map[string]string{}}
	s.native, err = newNativeSession(opts.Parent)
	if err != nil {
		cancel()
		return nil, err
	}
	s.verified, err = mullvadruntime.VerifyBrowser(filepath.Dir(opts.Executable))
	if err != nil {
		s.Close()
		return nil, err
	}
	// Launch only the manifest's executable from the pinned, resolved directory.
	s.command = exec.Command(filepath.Join(s.verified.Directory, "mullvadbrowser.exe"), "--first-startup", "--no-remote", "--profile", opts.ProfileDir, "--marionette", "--remote-allow-system-access", "--remote-debugging-port="+strconv.Itoa(port), "about:blank")
	s.command.Dir = s.verified.Directory
	s.command.Stderr = os.Stderr
	s.command.Env = browserEnvironment()
	configureProcess(s.command)
	if err := s.command.Start(); err != nil {
		s.Close()
		return nil, err
	}
	stopHiding := concealStartupWindows(s.command.Process)
	defer stopHiding()
	go func() {
		if err := s.command.Wait(); err != nil {
			log.Printf("mullvad process: %v", err)
		}
	}()
	s.driver, err = connectDriver(ctx, fmt.Sprintf("127.0.0.1:%d", opts.controlPort))
	if err != nil {
		s.Close()
		return nil, err
	}
	var browserInfo struct {
		Capabilities struct {
			PID          int    `json:"moz:processID"`
			WebSocketURL string `json:"webSocketUrl"`
		} `json:"capabilities"`
	}
	if err := s.driver.call(ctx, "WebDriver:NewSession", map[string]any{"acceptInsecureCerts": false, "webSocketUrl": true, "unhandledPromptBehavior": "dismiss"}, &browserInfo, nil); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.driver.call(ctx, "Marionette:SetContext", map[string]any{"value": "chrome"}, nil, nil); err != nil {
		s.Close()
		return nil, err
	}
	var browserWindow struct{ Handle, Context string }
	if err := s.Chrome(ctx, `const {NavigableManager}=ChromeUtils.importESModule("chrome://remote/content/shared/NavigableManager.sys.mjs");
return {handle:window.docShell.treeOwner.QueryInterface(Ci.nsIBaseWindow).nativeHandle, context:NavigableManager.getIdForBrowsingContext(window.browsingContext)};`, nil, &browserWindow); err != nil {
		s.Close()
		return nil, err
	}
	if browserWindow.Context == "" {
		s.Close()
		return nil, errors.New("Mullvad 管理窗口缺少上下文")
	}
	s.chromeContext = browserWindow.Context
	handle, err := strconv.ParseUint(browserWindow.Handle, 0, 64)
	if err != nil {
		s.Close()
		return nil, fmt.Errorf("Mullvad 窗口句柄无效：%w", err)
	}
	if err := s.native.track(browserInfo.Capabilities.PID, s.command.Process.Pid); err != nil {
		s.Close()
		return nil, err
	}
	if err := s.native.prepareWindow(uintptr(handle)); err != nil {
		s.Close()
		return nil, err
	}
	stopHiding()
	if err := s.Chrome(ctx, `
const {RemoteAgent}=ChromeUtils.importESModule("chrome://remote/content/components/RemoteAgent.sys.mjs");
return RemoteAgent.browserStartupFinished.then(()=>new Promise(resolve=>{
  const pref="browser.security_level.noscript_inited";
  const ready=()=>{
    if (!Services.prefs.getBoolPref(pref,false)) return;
    Services.prefs.removeObserver(pref,ready);
    resolve(true);
  };
  Services.prefs.addObserver(pref,ready);
  ready();
}));
`, nil, nil); err != nil {
		s.Close()
		return nil, err
	}
	address := browserInfo.Capabilities.WebSocketURL
	if address == "" {
		s.Close()
		return nil, errors.New("Mullvad 未提供页面控制地址")
	}
	for {
		conn, _, dialErr := websocket.Dial(ctx, address, nil)
		if dialErr == nil {
			s.conn = conn
			break
		}
		select {
		case <-ctx.Done():
			s.Close()
			return nil, fmt.Errorf("启动 Mullvad Browser 超时：%w", ctx.Err())
		case <-time.After(15 * time.Millisecond):
		}
	}
	s.conn.SetReadLimit(16 << 20)
	go s.read()

	var tree struct {
		Contexts []struct {
			Context string `json:"context"`
			URL     string `json:"url"`
			Scope   string `json:"moz:scope"`
		} `json:"contexts"`
	}
	if err := s.Call(ctx, "browsingContext.getTree", map[string]any{}, &tree); err != nil {
		s.Close()
		return nil, err
	}
	if len(tree.Contexts) == 0 {
		s.Close()
		return nil, errors.New("Mullvad Browser 未创建页面")
	}
	if err := s.initializeManagement(ctx, opts.KeepLogin, opts.Shortcuts); err != nil {
		s.Close()
		return nil, err
	}
	s.active = tree.Contexts[0].Context
	// The startup page is adopted by the first application tab.
	s.parents[s.active] = ""
	events := []string{
		"browsingContext.contextCreated", "browsingContext.contextDestroyed",
		"browsingContext.navigationStarted", "browsingContext.navigationCommitted", "browsingContext.navigationFailed",
		"browsingContext.historyUpdated", "browsingContext.fragmentNavigated",
		"browsingContext.domContentLoaded", "browsingContext.load",
		"network.beforeRequestSent", "network.fetchError", "script.message", "log.entryAdded",
	}
	if err := s.Call(ctx, "session.subscribe", map[string]any{"events": events}, nil); err != nil {
		s.Close()
		return nil, err
	}

	return s, nil
}

func (s *Session) Call(ctx context.Context, method string, params any, result any) error {
	id := s.sequence.Add(1)
	ch := make(chan response, 1)
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("Mullvad Browser 已关闭")
	}
	s.pending[id] = ch
	s.mu.Unlock()
	defer func() { s.mu.Lock(); delete(s.pending, id); s.mu.Unlock() }()
	payload, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if err := s.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		return err
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			if s.pump != nil {
				s.pump()
			}
		case reply := <-ch:
			if reply.Type == "error" {
				return fmt.Errorf("%s: %s (%s)", method, reply.Message, reply.Error)
			}
			if result != nil {
				return json.Unmarshal(reply.Result, result)
			}
			return nil
		case <-ctx.Done():
			return fmt.Errorf("%s: %w", method, ctx.Err())
		case <-s.ctx.Done():
			return fmt.Errorf("%s: Mullvad Browser 连接已结束", method)
		}
	}
}

func (s *Session) read() {
	defer s.notifyOwner()
	defer s.cancel()
	for {
		_, data, err := s.conn.Read(s.ctx)
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if !closed {
				log.Printf("mullvad control closed: %v", err)
			}
			return
		}
		var head response
		if json.Unmarshal(data, &head) != nil {
			continue
		}
		if head.Method == "log.entryAdded" {
			if notice := turnstileConsoleNotice(data); notice != "" {
				log.Print("browser: 网页报告 ", notice)
			}
			continue
		}
		if head.ID != 0 {
			s.mu.Lock()
			if ch := s.pending[head.ID]; ch != nil {
				ch <- head
			}
			s.mu.Unlock()
			continue
		}
		var event Event
		if json.Unmarshal(data, &event) != nil {
			continue
		}
		event, keep := event.decodePolicyMessage(s.chromeContext)
		if !keep {
			continue
		}
		s.mu.Lock()
		if event.Method == "browsingContext.contextCreated" {
			var entry struct {
				Context string `json:"context"`
				Parent  string `json:"parent"`
			}
			_ = json.Unmarshal(event.Params, &entry)
			s.parents[entry.Context] = entry.Parent
		}
		s.events = append(s.events, event)
		s.mu.Unlock()
		s.notifyOwner()
	}
}

func (s *Session) notifyOwner() {
	select {
	case s.eventWake <- struct{}{}:
	default:
	}
}

func (e Event) needsRequestPump() bool {
	return e.Method == RequestPolicyEvent || e.Method == "network.beforeRequestSent" || e.Method == "browsingContext.navigationStarted"
}

func (s *Session) Drain() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var events, requests []Event
	for _, event := range s.events {
		if event.needsRequestPump() {
			requests = append(requests, event)
		} else {
			events = append(events, event)
		}
	}
	s.events = requests
	return events
}

func (s *Session) RootContext(id string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for s.parents[id] != "" {
		id = s.parents[id]
	}
	return id
}

func (s *Session) ActiveContext() string { return s.active }
func (s *Session) Alive() bool           { return s.ctx.Err() == nil }
func (s *Session) Done() <-chan struct{} { return s.ctx.Done() }

func (s *Session) Evaluate(ctx context.Context, id, expression string, result any) error {
	var reply struct {
		Type   string `json:"type"`
		Result struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"result"`
		ExceptionDetails json.RawMessage `json:"exceptionDetails"`
	}
	err := s.Call(ctx, "script.evaluate", map[string]any{"expression": "JSON.stringify((" + expression + "))", "target": map[string]any{"context": id}, "awaitPromise": true}, &reply)
	if err != nil {
		return err
	}
	if reply.Type == "exception" {
		return fmt.Errorf("Mullvad 页面脚本执行失败：%s", reply.ExceptionDetails)
	}
	if result == nil || reply.Result.Type == "undefined" {
		return nil
	}
	return json.Unmarshal([]byte(reply.Result.Value), result)
}

func (s *Session) Close() {
	if s != nil {
		CloseSessions([]*Session{s}, s.pump)
	}
}

const browserExitGrace = 8 * time.Second

// CloseSessions asks every browser process to exit before waiting. Windows
// hooks and native cleanup stay on their owning thread; all kernels share the grace period.
func CloseSessions(sessions []*Session, pump func()) {
	var closing []*Session
	for _, s := range sessions {
		if s != nil && s.beginClose() {
			closing = append(closing, s)
		}
	}
	deadline := time.Now().Add(browserExitGrace)
	for time.Now().Before(deadline) {
		waiting := false
		for _, s := range closing {
			if s.native != nil && !s.native.exited() {
				waiting = true
				break
			}
		}
		if !waiting {
			break
		}
		if pump != nil {
			pump()
		}
		time.Sleep(10 * time.Millisecond)
	}
	for _, s := range closing {
		s.finishClose()
	}
}

func (s *Session) beginClose() bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.closed = true
	s.mu.Unlock()
	if s.Interactive() && s.conn != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_ = s.conn.Write(ctx, websocket.MessageText, []byte(`{"method":"app.close","params":{}}`))
		cancel()
	} else if s.Interactive() && s.native != nil {
		s.native.requestClose()
	}
	if s.driver != nil && s.ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.Chrome(ctx, "Services.startup.quit(Ci.nsIAppStartup.eForceQuit); return true;", nil, nil)
		cancel()
	}
	return true
}

func (s *Session) finishClose() {
	s.cancel()
	if s.conn != nil {
		s.conn.CloseNow()
	}
	if s.driver != nil {
		s.driver.conn.Close()
	}
	if s.native != nil {
		s.native.close()
	}
	if s.command != nil && s.command.Process != nil {
		_ = s.command.Process.Kill()
		if s.commandDone != nil {
			select {
			case <-s.commandDone:
			case <-time.After(browserExitGrace):
			}
		}
	}
	if s.verified != nil {
		s.verified.Close()
	}
	if s.desktop != nil {
		s.desktop.Close()
	}
	if s.profileLease != nil {
		_ = s.profileLease.Close()
	}
}

func prepareProfile(opts Options) error {
	if err := os.MkdirAll(filepath.Join(opts.ProfileDir, "chrome"), 0700); err != nil {
		return err
	}
	proxyHost, proxyPort, err := net.SplitHostPort(opts.ProxyAddr)
	if err != nil {
		return fmt.Errorf("Mullvad 代理地址无效：%w", err)
	}
	port, err := strconv.Atoi(proxyPort)
	if err != nil {
		return err
	}
	// Gecko owns non-client hit testing in its standalone Windows frame. The
	// embedded viewport has its own hosting window and keeps the system caption.
	tabsInTitlebar := 0
	if opts.Standalone {
		tabsInTitlebar = 1
	}
	prefs := map[string]any{
		"browser.tabs.inTitlebar":     tabsInTitlebar,
		"browser.startup.blankWindow": false,
		// Independent windows use Mullvad's letterboxing. Set it explicitly
		// when opening a profile previously used in an embedded window.
		"privacy.resistFingerprinting.letterboxing":           opts.Standalone,
		"browser.security_level.noscript_inited":              false,
		"toolkit.legacyUserProfileCustomizations.stylesheets": true,
		"browser.privatebrowsing.autostart":                   !opts.KeepLogin,
		"signon.rememberSignons":                              opts.KeepLogin,
		// Gecko ties the password form submission listener to this preference.
		"signon.formlessCapture.enabled":      opts.KeepLogin,
		"security.nocertdb":                   !opts.KeepLogin,
		"privacy.sanitize.sanitizeOnShutdown": !opts.KeepLogin,
		"network.proxy.type":                  1, "network.proxy.http": proxyHost, "network.proxy.http_port": port,
		"network.proxy.ssl": proxyHost, "network.proxy.ssl_port": port,
		"network.proxy.no_proxies_on":   "localhost, 127.0.0.1, [::1]",
		"network.proxy.failover_direct": false,
		"network.trr.mode":              5,
		"network.dns.disablePrefetch":   true, "network.prefetch-next": false, "network.predictor.enabled": false,
		"network.http.http3.enable":           false,
		"media.peerconnection.ice.proxy_only": true, "network.protocol-handler.external-default": false,
		"network.protocol-handler.external.mailto": false,
		"permissions.default.camera":               2, "permissions.default.microphone": 2, "permissions.default.geo": 2,
		"permissions.default.desktop-notification": 2,
		"browser.link.open_newwindow":              3, "browser.link.open_newwindow.restriction": 0,
		"browser.tabs.loadDivertedInBackground": true, "dom.disable_open_during_load": true,
		"browser.tabs.warnOnClose": false, "browser.warnOnQuit": false,
		"browser.shell.checkDefaultBrowser": false,
		"browser.startup.page":              0, "browser.startup.homepage": "about:blank",
		"browser.newtabpage.enabled": false, "browser.sessionstore.resume_from_crash": false,
	}
	if opts.Standalone {
		// A stalled GPU child blocks the first paint. Allow one retry before
		// Gecko's own fallback, leaving the renderer and sandbox choices to it.
		prefs["layers.gpu-process.startup_timeout_ms"] = 4000
		prefs["layers.gpu-process.max_launch_attempts"] = 1
	}
	if opts.controlPort != 0 {
		prefs["marionette.port"] = opts.controlPort
		prefs["remote.prefs.recommended"] = false
	}
	var config strings.Builder
	for name, value := range prefs {
		encoded, _ := json.Marshal(value)
		fmt.Fprintf(&config, "user_pref(%s, %s);\n", strconv.Quote(name), encoded)
	}
	if err := os.WriteFile(filepath.Join(opts.ProfileDir, "user.js"), []byte(config.String()), 0600); err != nil {
		return err
	}
	const chromeCSS = `
#navigator-toolbox, #notifications-toolbar, #sidebar-main, #sidebar-box, #statuspanel {
  display: none !important;
}
:root[inDOMFullscreen] #shanshui-tabs,
:root[inDOMFullscreen] #shanshui-tabs ~ #shanshui-navigation {
  display: none !important;
}
`
	return os.WriteFile(filepath.Join(opts.ProfileDir, "chrome", "userChrome.css"), []byte(chromeCSS), 0600)
}

func browserEnvironment() []string {
	result := make([]string, 0, len(os.Environ()))
	for _, value := range os.Environ() {
		name, _, _ := strings.Cut(value, "=")
		if strings.EqualFold(name, "XUL_APP_FILE") || strings.EqualFold(name, "MOZ_MARIONETTE") || strings.HasPrefix(name, "SHANSHUI_") || strings.HasPrefix(name, "WEBVIEW2_") {
			continue
		}
		result = append(result, value)
	}
	return result
}

func (s *Session) SetPump(pump func()) { s.pump = pump }
func (s *Session) DrainRequests() []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var requests, other []Event
	for _, event := range s.events {
		if event.needsRequestPump() {
			requests = append(requests, event)
		} else {
			other = append(other, event)
		}
	}
	s.events = other
	return requests
}
