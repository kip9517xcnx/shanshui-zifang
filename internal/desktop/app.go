package desktop

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/applog"
	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserhost"
	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/component"
	"github.com/shanshuiapi/shanshui-zifang/internal/forwardgroup"
	"github.com/shanshuiapi/shanshui-zifang/internal/platform"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

func appVersion(versionText string) string {
	version := strings.TrimSpace(versionText)
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return version
	}
	var revision string
	var modified bool
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			modified = setting.Value == "true"
		}
	}
	if len(revision) >= 7 {
		version += " · " + revision[:7]
		if modified {
			version += "（本地修改）"
		}
	}
	return version
}

// OpenBrowserRequest is emitted by the frontend when the user opens a site.
type OpenBrowserRequest struct {
	ExpectedRouteID string `json:"expectedRouteId,omitempty"`
	SiteID          string `json:"siteId"`
	SiteName        string `json:"siteName"`
	TunnelID        string `json:"tunnelId,omitempty"`
	BrowserID       string `json:"browserId,omitempty"`
	URL             string `json:"url"`
}

// AppEnv is emitted to the frontend once the window runtime is ready.
type AppEnv struct {
	DataDir          string `json:"dataDir"`
	Version          string `json:"version"`
	RuntimeVersion   string `json:"runtimeVersion"`
	RuntimeInstalled bool   `json:"runtimeInstalled"`
}

type LogEvent struct {
	Time   string `json:"time"`
	Level  string `json:"level"`
	Source string `json:"source"`
	Text   string `json:"text"`
}

type logBroadcast struct {
	ch chan string
}

func (w *logBroadcast) Write(p []byte) (int, error) {
	select {
	case w.ch <- string(p):
	default:
	}
	return len(p), nil
}

type SiteView struct {
	ID                 string   `json:"id"`
	Name               string   `json:"name"`
	TunnelID           string   `json:"tunnelId"`
	BrowserID          string   `json:"browserId,omitempty"`
	URL                string   `json:"url"`
	KeepLogin          bool     `json:"keepLogin"`
	LoginMode          string   `json:"loginMode,omitempty"`
	AllowHosts         []string `json:"allowHosts,omitempty"`
	AllowedPermissions []string `json:"allowedPermissions,omitempty"`
	AllowWebRTC        bool     `json:"allowWebRTC,omitempty"`
	TunnelStatus       string   `json:"tunnelStatus"`
}

type SiteSaveRequest struct {
	ID                 string   `json:"id"`
	RequestID          string   `json:"requestId,omitempty"`
	Name               string   `json:"name"`
	TunnelID           string   `json:"tunnelId"`
	BrowserID          string   `json:"browserId,omitempty"`
	URL                string   `json:"url"`
	KeepLogin          bool     `json:"keepLogin"`
	LoginMode          string   `json:"loginMode,omitempty"`
	AllowHosts         []string `json:"allowHosts,omitempty"`
	AllowedPermissions []string `json:"allowedPermissions,omitempty"`
	AllowWebRTC        bool     `json:"allowWebRTC,omitempty"`
}

type SiteDeleteRequest struct {
	ID        string `json:"id"`
	RequestID string `json:"requestId,omitempty"`
}

type AppSettings struct {
	AutoConnectOnLaunch bool   `json:"autoConnectOnLaunch"`
	LaunchAtLogin       bool   `json:"launchAtLogin"`
	DefaultKeepLogin    bool   `json:"defaultKeepLogin"`
	CloseToTray         bool   `json:"closeToTray"`
	KeepAliveSeconds    int    `json:"keepAliveSeconds"`
	Theme               string `json:"theme,omitempty"`
	RequestID           string `json:"requestId,omitempty"`
}

func init() {
	application.RegisterEvent[AppEnv]("app:env")
	application.RegisterEvent[map[string]any]("ui:ready")
	application.RegisterEvent[map[string]any]("site:list-request")
	application.RegisterEvent[SiteSaveRequest]("site:save")
	application.RegisterEvent[SiteDeleteRequest]("site:delete")
	application.RegisterEvent[map[string]any]("logs:list-request")
	application.RegisterEvent[map[string]any]("logs:export-request")
	application.RegisterEvent[map[string]any]("settings:request")
	application.RegisterEvent[AppSettings]("settings:save")
	application.RegisterEvent[map[string]any]("app:open-data-dir")
	application.RegisterEvent[map[string]any]("profile:backups-request")
	application.RegisterEvent[RestoreProfileRequest]("profile:restore-backup")
	application.RegisterEvent[map[string]any]("vault:unlock")
	application.RegisterEvent[map[string]any]("portable:status-request")
	application.RegisterEvent[map[string]any]("portable:enable")
	application.RegisterEvent[map[string]any]("portable:disable")
	application.RegisterEvent[map[string]any]("portable:recover")
	application.RegisterEvent[map[string]any]("portable:change-password")
}

type desktopApp struct {
	trayIcon          []byte
	version           string
	wallet            walletHost
	browserComponent  *component.Manager
	torDirectory      string
	torStateRoot      string
	app               *application.App
	mainWindow        *application.WebviewWindow
	tray              *nativeTray
	trayEnabled       bool
	trayMu            sync.Mutex
	trayHintShown     bool
	mainHidden        bool
	mu                sync.Mutex
	browserLifecycle  sync.RWMutex
	browserMu         sync.Mutex
	browserHosts      map[string]*browserHostSlot
	browserDataDir    string
	browserVisible    bool
	browserSites      map[string]OpenBrowserRequest
	browserOrder      []string
	browserTunnelHost map[string]string
	windowRevision    uint64
	sessionMu         sync.Mutex
	session           *browsersession.Store
	uiReady           bool
	logMu             sync.Mutex
	logHistory        []LogEvent
	autoStartMu       sync.Mutex
	autoStarted       map[string]bool
	logPath           string
	settings          profile.Settings
	routeManager      *route.Manager
	sshauth           *sshauth.Service
	forwards          *forwardgroup.Manager
	runtimeMu         sync.Mutex
	browserRuntimes   map[string]*browserruntime.Runtime
	hostKeyPending    map[string]string
	serverCtlMu       sync.Mutex
	serverStopped     map[string]bool
	hostKeyLoopOnce   sync.Once
	migrationReport   profile.RouteMigrationReport
	migrationReported bool
	store             *profile.Store
	secretLedger      string
	portablePath      string
	portableLocked    bool
	quitting          bool
}

// Run starts the browser controller or the desktop management application.
func Run(assets fs.FS, trayIcon []byte, version string) {
	// The same executable runs as the independent browserhost child. It must
	// return before Wails or the management window are initialized.
	executable, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	if isGeneratedBrowserExecutable(executable) || (len(os.Args) > 1 && os.Args[1] == "--instance") {
		os.Exit(browserhost.RunStandaloneCommand(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "--browserhost-control" {
		dataDir := os.Getenv("SHANSHUI_BROWSERHOST_DATA")
		visibleValue := strings.ToLower(strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_VISIBLE")))
		visible := visibleValue == "1" || visibleValue == "true"
		if dataDir == "" {
			log.Print("browserhost: SHANSHUI_BROWSERHOST_DATA is empty")
			os.Exit(2)
		}
		log.Printf("browserhost: starting data=%s visible=%t", dataDir, visible)
		if err := browserhost.RunControl(context.Background(), dataDir, os.Stdin, os.Stdout, browserhost.WithVisible(visible)); err != nil {
			log.Printf("browserhost: %v", err)
			os.Exit(1)
		}
		return
	}

	d := &desktopApp{trayIcon: trayIcon, version: appVersion(version)}

	testMode := os.Getenv("SHANSHUI_TEST") == "1"
	startHidden := testMode || os.Getenv("SHANSHUI_START_HIDDEN") == "1"
	webviewDir := "webview2"
	if override := os.Getenv("SHANSHUI_WEBVIEW_DIR"); override != "" {
		webviewDir = override
	}

	paths, err := platform.ResolveWithExecutable(executable)
	if err != nil {
		log.Fatal(err)
	}
	if err := paths.Ensure(); err != nil {
		platform.ShowFatalError("山水·子房", "无法创建绿色数据目录：\n"+err.Error())
		return
	}
	if logFile, err := applog.Open(filepath.Join(paths.LogsDir, "app.log"), 5<<20); err == nil {
		d.logPath = filepath.Join(paths.LogsDir, "app.log")
		logLines := make(chan string, 256)
		log.SetOutput(appLogOutput(logFile, logLines, os.Stderr))
		go d.forwardLogLines(logLines)
		defer logFile.Close()
	} else {
		log.Printf("app log unavailable: %v", err)
	}
	releaseInstance, alreadyRunning, err := platform.AcquireSingleInstance(paths.DataDir)
	if err != nil {
		platform.ShowFatalError("山水·子房", "无法初始化单实例锁：\n"+err.Error())
		return
	}
	if alreadyRunning {
		if platform.SignalActivationWithRetry(paths.DataDir) {
			log.Printf("existing instance activation requested")
			return
		}
		platform.ShowFatalError("山水·子房已在运行", "同一个数据目录已经有一个山水·子房实例在运行。\n\n请先退出已运行的实例，避免两个进程同时写入加密数据。")
		return
	}
	defer releaseInstance()
	session, savedSnapshot, sessionErr := browsersession.OpenForRun(filepath.Join(paths.DataDir, "browser-session.dpapi"))
	if sessionErr == nil {
		sessionErr = session.BeginRun()
	}
	if sessionErr == nil {
		d.session = session
	} else {
		log.Printf("browser session unavailable: %v", sessionErr)
	}
	d.secretLedger = filepath.Join(paths.DataDir, "pending-exports")
	if err := atomicfile.CleanExports(d.secretLedger); err != nil {
		log.Printf("有中断的敏感文件导出等待清理")
	}
	activationHandle, activationErr := platform.CreateActivationEvent(paths.DataDir)
	if activationErr != nil {
		log.Printf("activation event unavailable: %v", activationErr)
	}
	defer platform.CloseActivation(activationHandle)
	log.Printf("山水·子房 starting version=%s data=%s", d.version, paths.DataDir)
	runtimeInfo := platform.DetectWebView2Runtime()
	if !runtimeInfo.Installed {
		platform.ShowFatalError("山水·子房 · 缺少 WebView2 Runtime", runtimeInfo.FriendlyError())
		return
	}
	profilePath := filepath.Join(paths.DataDir, "profiles.dpapi")
	restoreErr := profile.ApplyPendingRestore(profilePath)
	if restoreErr != nil {
		log.Printf("profile restore failed: %v", restoreErr)
	}
	portableLocked, err := profile.IsPortableFile(profilePath)
	if err != nil {
		platform.ShowFatalError("山水·子房 · 无法读取加密配置", "无法判断配置文件加密模式，已停止启动以避免覆盖数据。\n\n"+err.Error())
		return
	}
	var profileStore *profile.Store
	if portableLocked {
		log.Printf("portable vault requires password: %s", profilePath)
	} else {
		profileStore, err = profile.Open(profilePath)
		if err != nil {
			platform.ShowFatalError("山水·子房 · 无法读取加密配置", "加密 profile/known_hosts 读取失败，已停止启动以避免覆盖数据。\n\n"+err.Error())
			return
		}
	}
	profileCount := 0
	if profileStore != nil {
		profileCount = len(profileStore.Profiles())
	}
	log.Printf("WebView2 Runtime %s; data root %s; profiles %d", runtimeInfo.Version, paths.DataDir, profileCount)

	browserArgs := []string{}
	if os.Getenv("SHANSHUI_DEBUG") == "1" {
		browserArgs = append(browserArgs, "--remote-debugging-port=9222")
	}

	app := application.New(application.Options{
		Name:        "山水·子房",
		Description: "安全链路与隐私浏览器",
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Windows: application.WindowsOptions{
			// 绿色版：全部数据放在 exe 同级的 data/ 下。
			WebviewUserDataPath:   paths.WebView2Path(webviewDir),
			AdditionalBrowserArgs: browserArgs,
		},
	})
	d.app = app
	d.registerComponents(app, paths.ExecutableDir)
	d.torStateRoot = filepath.Join(paths.DataDir, "tor")
	d.browserDataDir = paths.BrowserWebView2Dir
	d.browserVisible = !testMode
	d.mainHidden = startHidden
	d.settings = profile.Settings{
		AutoConnectOnLaunch: true, DefaultKeepLogin: true, DefaultKeepLoginSet: true,
		CloseToTray: true, CloseToTraySet: true,
		KeepAliveSeconds: 30, KeepAliveSet: true,
	}
	d.portablePath = profilePath
	d.portableLocked = portableLocked
	d.forwards = forwardgroup.New(nil)
	d.browserRuntimes = map[string]*browserruntime.Runtime{}
	d.hostKeyPending = map[string]string{}
	if profileStore != nil {
		d.attachStore(profileStore)
	}

	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "山水·子房 · 安全链路",
		Width:            platform.DefaultWindowWidth,
		Height:           platform.DefaultWindowHeight,
		MinWidth:         1080,
		MinHeight:        720,
		Frameless:        true,
		Hidden:           startHidden,
		BackgroundColour: application.NewRGB(243, 243, 243),
		URL:              "/",
		Windows: application.WindowsWindow{
			// Native WebView2 non-client regions for app-region drag/resize.
			NonClientRegionSupport: true,
			HiddenOnTaskbar:        testMode,
		},
	})
	d.mainWindow = mainWindow

	// Closing the main window keeps Shanshui running but minimizes it to the
	// taskbar, so there is always a visible entry point even when Windows
	// places the tray icon in the hidden-icon overflow.
	mainWindow.RegisterHook(events.Common.WindowClosing, func(event *application.WindowEvent) {
		d.mu.Lock()
		quitting := d.quitting
		d.mu.Unlock()
		if quitting {
			return
		}
		event.Cancel()
		d.trayMu.Lock()
		trayExists := d.tray != nil
		trayAvailable := trayExists && d.tray.available
		d.trayMu.Unlock()
		if d.settings.CloseToTray && trayExists && !trayAvailable {
			// Refresh once in case the shell lost the icon after an Explorer
			// restart; only fall back to the taskbar if it is still unusable.
			d.applyTrayState()
			d.trayMu.Lock()
			trayExists = d.tray != nil
			trayAvailable = trayExists && d.tray.available
			d.trayMu.Unlock()
		}
		if d.settings.CloseToTray && trayExists && trayAvailable {
			mainWindow.Hide()
			d.mainHidden = true
			d.showTrayHintOnce()
			log.Printf("main window hidden to tray")
			return
		}
		if d.settings.CloseToTray {
			// No usable tray icon: keep a taskbar entry instead of making the
			// window unreachable.
			mainWindow.Minimise()
			log.Printf("tray unavailable; main window minimized to taskbar")
			return
		}
		log.Printf("main window close requested app exit")
		go d.requestQuit()
	})

	d.registerRuntimeEvents(app)
	d.registerServerResources(app)
	d.registerTerminal(app)
	d.registerWallet(app, filepath.Join(paths.DataDir, "wallets"))
	reportRestore := sync.OnceFunc(func() {
		if sessionErr != nil {
			d.emitSettingsError("标签恢复暂不可用：" + sessionErr.Error())
		} else if savedSnapshot != "" {
			d.emitSettingsError("旧标签记录无法读取，原件已保存在数据目录的 " + filepath.Base(savedSnapshot) + "。从现在起会记录新打开的标签。")
		}
		if restoreErr != nil {
			d.emitSettingsError("配置备份未恢复：" + restoreErr.Error())
		}
	})
	app.Event.On("ui:ready", func(_ *application.CustomEvent) {
		reportRestore()
		d.sessionMu.Lock()
		d.uiReady = true
		d.sessionMu.Unlock()
		app.Event.Emit("app:env", AppEnv{
			DataDir:          paths.DataDir,
			Version:          d.version,
			RuntimeVersion:   runtimeInfo.Version,
			RuntimeInstalled: runtimeInfo.Installed,
		})
		if d.trayEnabled {
			d.startTray()
		}
		app.Event.Emit("portable:status", d.portableStatusView())
		d.browserMu.Lock()
		d.emitBrowserWindowsLocked()
		d.browserMu.Unlock()
		d.emitRuntimeLists()
		d.emitSiteList()
		d.broadcastHostKeyPending()
		d.emitMigrationReport()
		if d.portableLocked {
			app.Event.Emit("app:locked", map[string]any{"portable": true})
			return
		}
		application.InvokeAsync(func() {
			d.startAutoConnect()
		})
	})
	app.Event.On("site:list-request", func(_ *application.CustomEvent) {
		d.emitSiteList()
	})
	app.Event.On("site:save", d.onSiteSave)
	app.Event.On("site:delete", d.onSiteDelete)
	app.HandleStream("browser-passwords", d.handleBrowserPasswords)
	app.HandleStream("browser-bookmarks", d.handleBrowserBookmarks)
	app.HandleStream("browser-password-transfer", d.handleBrowserPasswordTransfer)
	app.HandleStream("ssh-keys", d.handleSSHKeys)
	app.HandleStream("profile-restore", d.handleProfileRestore)
	app.Event.On("vault:unlock", func(event *application.CustomEvent) {
		password := ""
		if m, ok := event.Data.(map[string]any); ok {
			password = stringValue(m["password"])
		}
		d.handleVaultUnlock(password)
	})
	app.Event.On("portable:status-request", func(_ *application.CustomEvent) {
		app.Event.Emit("portable:status", d.portableStatusView())
	})
	app.Event.On("portable:enable", d.onPortableEnable)
	app.Event.On("portable:disable", d.onPortableDisable)
	app.Event.On("portable:recover", d.onPortableRecover)
	app.Event.On("portable:change-password", d.onPortableChangePassword)
	app.Event.On("logs:list-request", func(_ *application.CustomEvent) {
		app.Event.Emit("logs:list", d.logSnapshot())
	})
	app.Event.On("logs:export-request", d.onLogsExport)
	app.Event.On("settings:request", func(_ *application.CustomEvent) {
		app.Event.Emit("settings:data", d.settingsView())
	})
	app.Event.On("settings:save", d.onSettingsSave)
	app.Event.On("app:open-data-dir", func(_ *application.CustomEvent) {
		if err := platform.OpenFolder(paths.DataDir); err != nil {
			d.emitSettingsError(err.Error())
		}
	})
	app.Event.On("profile:backups-request", d.onProfileBackupsRequest)
	app.Event.On("profile:restore-backup", d.onProfileRestore)
	app.Event.On("ui:quit", func(_ *application.CustomEvent) {
		d.quit()
	})

	d.trayEnabled = !testMode || os.Getenv("SHANSHUI_TRAY_TEST") == "1"

	if activationHandle != 0 {
		go func() {
			for platform.WaitActivation(activationHandle) {
				d.mu.Lock()
				quitting := d.quitting
				d.mu.Unlock()
				if quitting {
					return
				}
				application.InvokeAsync(func() {
					d.showMain()
				})
			}
		}()
	}

	app.OnShutdown(func() {
		d.wallet.stop()
		if d.forwards != nil {
			d.forwards.StopAll()
		}
		d.closeAllBrowserHosts()
	})

	go d.trafficLoop()

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

func (d *desktopApp) stopAllTunnels() {
	d.wallet.disconnect()
	d.autoStartMu.Lock()
	if d.forwards != nil {
		d.forwards.StopAll()
	}
	if d.store != nil {
		if d.autoStarted == nil {
			d.autoStarted = map[string]bool{}
		}
		for _, rule := range d.store.ForwardRules() {
			d.autoStarted["forward:"+rule.ID] = true
		}
	}
	d.autoStartMu.Unlock()
	d.closeAllBrowserHosts()
	d.stopAllServers()
	if d.app != nil {
		d.app.Event.Emit("ui:stop-all")
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) attachStore(store *profile.Store) {
	if store == nil {
		return
	}
	d.mu.Lock()
	d.store = store
	d.portableLocked = false
	d.mu.Unlock()
	d.settings = store.Settings()
	if d.routeManager != nil {
		d.routeManager.SetKeepAlive(d.settings.EffectiveKeepAliveSeconds())
	}
	if !d.settings.Configured {
		d.settings.AutoConnectOnLaunch = true
	}
	if !d.settings.DefaultKeepLoginSet {
		d.settings.DefaultKeepLogin = true
		d.settings.DefaultKeepLoginSet = true
	}
	if !d.settings.CloseToTraySet {
		d.settings.CloseToTray = true
		d.settings.CloseToTraySet = true
	}
	if d.settings.Configured || d.settings.LaunchAtLogin {
		if exe, err := os.Executable(); err == nil {
			if err := platform.SetLaunchAtLogin(d.settings.LaunchAtLogin, exe); err != nil {
				log.Printf("refresh autostart: %v", err)
			}
		}
	}
	d.initRouteRuntime(store)
	log.Printf("profile store attached: %d sites, %d servers, %d routes, %d browsers",
		len(store.Sites()), len(store.Servers()), len(store.Routes()), len(store.Browsers()))
	if d.app != nil {
		d.app.Event.Emit("settings:data", d.settingsView())
		d.emitSiteList()
		d.emitRuntimeLists()
	}
	go d.refreshTray()
}

func (d *desktopApp) handleVaultUnlock(password string) {
	if d.portableLocked {
		d.unlockPortable(password)
	}
}

func (d *desktopApp) unlockPortable(password string) {
	store, err := profile.OpenPortable(d.portablePath, password)
	if err != nil {
		log.Printf("portable unlock failed: %v", err)
		if d.app != nil {
			d.app.Event.Emit("vault:auth-failed", map[string]string{"message": "主密码错误或加密文件损坏"})
			d.app.Event.Emit("app:lock-error", map[string]string{"message": "主密码错误或加密文件损坏"})
		}
		return
	}
	d.attachStore(store)
	log.Printf("portable vault unlocked")
	if d.app != nil {
		d.app.Event.Emit("app:unlocked", map[string]any{"portable": true})
	}
	d.startAutoConnect()
}

func (d *desktopApp) unlockedManagementStore(window application.Window) *profile.Store {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mainWindow == nil || window != d.mainWindow || d.portableLocked {
		return nil
	}
	return d.store
}

func (d *desktopApp) showMain() {
	if d.mainWindow == nil {
		return
	}
	d.mainHidden = false
	d.mainWindow.Restore()
	d.mainWindow.Show()
	d.mainWindow.Focus()
	log.Printf("main window shown")
}

func (d *desktopApp) quit() {
	d.wallet.stop()
	d.mu.Lock()
	d.quitting = true
	d.mu.Unlock()
	d.stopTray()
	if d.forwards != nil {
		d.forwards.StopAll()
	}
	d.closeAllBrowserHosts()
	if d.routeManager != nil {
		d.routeManager.CloseAll()
	}
	d.app.Quit()
}

func (d *desktopApp) settingsView() AppSettings {
	if d.store == nil {
		return AppSettings{AutoConnectOnLaunch: true, DefaultKeepLogin: true, KeepAliveSeconds: 30}
	}
	return AppSettings{
		AutoConnectOnLaunch: d.settings.AutoConnectOnLaunch,
		LaunchAtLogin:       d.settings.LaunchAtLogin,
		DefaultKeepLogin:    d.settings.DefaultKeepLogin,
		CloseToTray:         d.settings.CloseToTray,
		KeepAliveSeconds:    d.settings.EffectiveKeepAliveSeconds(),
		Theme:               d.settings.Theme,
	}
}

func (d *desktopApp) portableStatusView() map[string]any {
	enabled := d.portableLocked
	if d.store != nil {
		enabled = enabled || d.store.PortableMode()
	}
	return map[string]any{
		"enabled":       enabled,
		"startupLocked": d.portableLocked,
		"backupFile":    "profiles.dpapi.pre-portable.bak",
	}
}

func (d *desktopApp) onPortableEnable(event *application.CustomEvent) {
	if d.store == nil {
		d.emitPortableError("加密配置尚未解锁")
		return
	}
	if d.store.PortableMode() {
		d.emitPortableError("已经处于可移植加密模式")
		return
	}
	password := ""
	if m, ok := event.Data.(map[string]any); ok {
		password = stringValue(m["password"])
	}
	if len(password) < 12 {
		d.emitPortableError("主密码至少需要 12 个字符")
		return
	}
	recovery, err := d.store.EnablePortable(password)
	if err != nil {
		log.Printf("enable portable mode failed: %v", err)
		d.emitPortableError("开启可移植加密失败：" + err.Error())
		return
	}
	log.Printf("portable mode enabled; DPAPI backup=%s", d.store.Path()+".pre-portable.bak")
	if d.app != nil {
		d.app.Event.Emit("portable:enabled", map[string]string{
			"recoveryKey": recovery,
			"backupFile":  d.store.Path() + ".pre-portable.bak",
		})
		d.app.Event.Emit("portable:status", d.portableStatusView())
	}
}

func (d *desktopApp) onPortableDisable(_ *application.CustomEvent) {
	if d.store == nil {
		d.emitPortableError("加密配置尚未解锁")
		return
	}
	if !d.store.PortableMode() {
		d.emitPortableError("当前不是可移植加密模式")
		return
	}
	if err := d.store.DisablePortable(); err != nil {
		log.Printf("disable portable mode failed: %v", err)
		d.emitPortableError("关闭可移植加密失败：" + err.Error())
		return
	}
	log.Printf("portable mode disabled; restored DPAPI storage")
	if d.app != nil {
		d.app.Event.Emit("portable:disabled", map[string]string{"message": "已恢复为 Windows 本机 DPAPI 加密"})
		d.app.Event.Emit("portable:status", d.portableStatusView())
	}
}

func (d *desktopApp) onPortableRecover(event *application.CustomEvent) {
	if !d.portableLocked {
		d.emitPortableError("当前不需要恢复解锁")
		return
	}
	recoveryKey := ""
	newPassword := ""
	if m, ok := event.Data.(map[string]any); ok {
		recoveryKey = stringValue(m["recoveryKey"])
		newPassword = stringValue(m["newPassword"])
	}
	if len(newPassword) < 12 {
		d.emitPortableError("新的主密码至少需要 12 个字符")
		return
	}
	newRecovery, err := profile.RecoverPortable(d.portablePath, recoveryKey, newPassword)
	if err != nil {
		log.Printf("portable recovery failed: %v", err)
		d.emitPortableError("恢复密钥无效或文件损坏")
		if d.app != nil {
			d.app.Event.Emit("app:recover-error", map[string]string{"message": "恢复密钥无效或文件损坏"})
		}
		return
	}
	store, err := profile.OpenPortable(d.portablePath, newPassword)
	if err != nil {
		log.Printf("open recovered portable store failed: %v", err)
		d.emitPortableError("恢复后打开密码库失败：" + err.Error())
		return
	}
	d.attachStore(store)
	log.Printf("portable vault recovered with new password")
	if d.app != nil {
		d.app.Event.Emit("app:unlocked", map[string]any{"portable": true, "recovered": true})
		d.app.Event.Emit("portable:recovered", map[string]string{"recoveryKey": newRecovery})
	}
	d.startAutoConnect()
}

func (d *desktopApp) onPortableChangePassword(event *application.CustomEvent) {
	if d.store == nil || !d.store.PortableMode() {
		d.emitPortableError("当前不是可移植加密模式")
		return
	}
	oldPassword := ""
	newPassword := ""
	if m, ok := event.Data.(map[string]any); ok {
		oldPassword = stringValue(m["oldPassword"])
		newPassword = stringValue(m["newPassword"])
	}
	if len(newPassword) < 12 {
		d.emitPortableError("新的主密码至少需要 12 个字符")
		return
	}
	if oldPassword == newPassword {
		d.emitPortableError("新主密码不能与旧密码相同")
		return
	}
	if err := d.store.ChangePortablePassword(oldPassword, newPassword); err != nil {
		log.Printf("change portable password failed: %v", err)
		d.emitPortableError("修改主密码失败：旧密码错误或文件损坏")
		return
	}
	log.Printf("portable password changed; recovery key unchanged")
	if d.app != nil {
		d.app.Event.Emit("portable:password-changed", map[string]string{"message": "主密码已修改，恢复密钥仍然有效"})
		d.app.Event.Emit("portable:status", d.portableStatusView())
	}
}

func (d *desktopApp) emitPortableError(message string) {
	log.Printf("portable error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("portable:error", map[string]string{"message": message})
	}
}

func (d *desktopApp) onSettingsSave(event *application.CustomEvent) {
	req, ok := parseAppSettings(event.Data)
	if !ok {
		d.emitSettingsRequestError("", "设置参数无效")
		return
	}
	if d.store == nil {
		d.emitSettingsRequestError(req.RequestID, "加密配置尚未解锁")
		return
	}
	applyStartup := req.LaunchAtLogin != d.settings.LaunchAtLogin
	next := profile.Settings{
		AutoConnectOnLaunch: req.AutoConnectOnLaunch,
		LaunchAtLogin:       req.LaunchAtLogin,
		DefaultKeepLogin:    req.DefaultKeepLogin,
		DefaultKeepLoginSet: true,
		CloseToTray:         req.CloseToTray,
		CloseToTraySet:      true,
		KeepAliveSeconds:    req.KeepAliveSeconds,
		KeepAliveSet:        true,
		Theme:               req.Theme,
		Configured:          true,
	}
	if err := d.store.PutSettings(next); err != nil {
		d.emitSettingsRequestError(req.RequestID, "保存设置失败："+err.Error())
		return
	}
	d.settings = next
	if d.routeManager != nil {
		d.routeManager.SetKeepAlive(next.EffectiveKeepAliveSeconds())
	}
	message := "设置已保存"
	warning := false
	if applyStartup {
		exe, err := os.Executable()
		if err == nil {
			err = platform.SetLaunchAtLogin(next.LaunchAtLogin, exe)
		}
		if err != nil {
			warning = true
			message = "设置已保存，Windows 开机自启未同步，将在下次启动重试"
			log.Printf("apply autostart: %v", err)
		}
	}
	d.applyBrowserTheme()
	d.startAutoConnect()
	if d.app != nil {
		d.app.Event.Emit("settings:data", d.settingsView())
		d.app.Event.Emit("settings:saved", map[string]any{"requestId": req.RequestID, "message": message, "warning": warning})
	}
	go d.refreshTray()
}

func (d *desktopApp) emitSettingsRequestError(requestID, message string) {
	log.Printf("settings save error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("settings:request-error", map[string]any{"requestId": requestID, "message": message})
	}
}

func (d *desktopApp) emitSettingsError(message string) {
	log.Printf("settings error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("settings:error", map[string]string{"message": message})
	}
}

func parseAppSettings(data any) (AppSettings, bool) {
	if req, ok := data.(AppSettings); ok {
		return req, true
	}
	m, ok := data.(map[string]any)
	if !ok {
		return AppSettings{}, false
	}
	auto, _ := m["autoConnectOnLaunch"].(bool)
	launch, _ := m["launchAtLogin"].(bool)
	keepLogin, keepLoginSet := m["defaultKeepLogin"].(bool)
	if !keepLoginSet {
		keepLogin = true
	}
	closeToTray, closeToTraySet := m["closeToTray"].(bool)
	if !closeToTraySet {
		closeToTray = true
	}
	keepAlive := 30
	if _, present := m["keepAliveSeconds"]; present {
		keepAlive = intValue(m["keepAliveSeconds"])
		if keepAlive < 0 {
			keepAlive = 0
		}
	}
	return AppSettings{
		AutoConnectOnLaunch: auto, LaunchAtLogin: launch,
		DefaultKeepLogin: keepLogin, CloseToTray: closeToTray,
		KeepAliveSeconds: keepAlive, Theme: stringValue(m["theme"]),
		RequestID: stringValue(m["requestId"]),
	}, true
}

func (d *desktopApp) startAutoConnect() {
	if d.store == nil || d.routeManager == nil || d.portableLocked || !d.settings.AutoConnectOnLaunch {
		return
	}
	d.autoStartMu.Lock()
	if d.autoStarted == nil {
		d.autoStarted = map[string]bool{}
	}
	blocked := serversWithDirectDownstreamPaths(d.routeSnapshot())
	d.startAutoConnectServers(blocked)
	if d.forwards == nil {
		d.autoStartMu.Unlock()
		return
	}
	for _, rule := range d.store.ForwardRules() {
		key := "forward:" + rule.ID
		if !rule.AutoStart || d.autoStarted[key] || d.serverStoppedFlag(rule.ServerID) {
			continue
		}
		server, ok := d.findServer(rule.ServerID)
		if !ok || d.serverAutoConnectReason(server, blocked) != "" {
			continue
		}
		if err := d.forwards.Start(rule.ID); err != nil {
			err = fmt.Errorf("转发 %s 自动启动失败：%w", rule.ID, err)
			log.Printf("forward auto-start: %v", err)
			d.emitRuntimeError("forward:error", "", err.Error())
			continue
		}
		d.autoStarted[key] = true
	}
	d.autoStartMu.Unlock()
	d.refreshForwardBrowserPolicies()
	d.emitRuntimeLists()
}

func (d *desktopApp) siteViews() []SiteView {
	if d.store == nil {
		return nil
	}
	sites := d.store.Sites()
	statuses := make(map[string]string)
	for _, browser := range d.store.Browsers() {
		statuses[browser.ID] = d.browserDisplayStatus(browser)
	}
	out := make([]SiteView, 0, len(sites))
	for _, site := range sites {
		browserID := profile.SiteBrowserID(site)
		status, ok := statuses[browserID]
		if !ok {
			status = "stopped"
		}
		out = append(out, SiteView{
			ID: site.ID, Name: site.Name, TunnelID: site.TunnelID, BrowserID: browserID,
			URL: site.URL, KeepLogin: d.siteKeepLogin(site), LoginMode: site.LoginMode,
			AllowHosts: site.AllowHosts, AllowedPermissions: site.AllowedPermissions,
			AllowWebRTC: site.AllowWebRTC, TunnelStatus: status,
		})
	}
	return out
}

// tunnelWhitelistViews returns every browser's effective whitelist. The map
// key is the Browser.ID; migrated browser IDs equal the old tunnel IDs.
func (d *desktopApp) tunnelWhitelistViews() map[string][]string {
	out := map[string][]string{}
	if d.store == nil {
		return out
	}
	for id, hosts := range d.store.BrowserWhitelists() {
		if normalized := browserpolicy.NormalizeValues(hosts); len(normalized) > 0 {
			out[id] = normalized
		}
	}
	return out
}

func (d *desktopApp) emitSiteList() {
	if d.app == nil {
		return
	}
	d.app.Event.Emit("site:list", d.siteViews())
	d.app.Event.Emit("tunnel:whitelists", d.tunnelWhitelistViews())
}

func (d *desktopApp) onSiteSave(event *application.CustomEvent) {
	req, ok := parseSiteSaveRequest(event.Data)
	if !ok {
		d.emitSiteSaveError("", "站点参数无效")
		return
	}
	if d.store == nil {
		d.emitSiteSaveError(req.RequestID, "加密配置尚未解锁")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.URL = strings.TrimSpace(req.URL)
	browserID := strings.TrimSpace(req.BrowserID)
	if browserID == "" {
		browserID = strings.TrimSpace(req.TunnelID)
	}
	if req.Name == "" || browserID == "" || req.URL == "" {
		d.emitSiteSaveError(req.RequestID, "站点名称、绑定浏览器和地址不能为空")
		return
	}
	browser, browserOK := d.findBrowser(browserID)
	if !browserOK {
		d.emitSiteSaveError(req.RequestID, "绑定浏览器不存在，请先创建浏览器")
		return
	}
	parsed, err := url.Parse(req.URL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		d.emitSiteSaveError(req.RequestID, "站点地址必须是 http/https URL")
		return
	}
	if !browserpolicy.IsLoopback(parsed.Hostname()) &&
		(browser.RouteID == "" || browserID == browseridentity.LocalID) {
		d.emitSiteSaveError(req.RequestID, "该浏览器未绑定链路，不能添加外部站点")
		return
	}
	req.AllowHosts = browserpolicy.NormalizeValues(req.AllowHosts)
	legacyAllowAutofill := false
	var previousBrowser string
	// The whitelist is tunnel-level now. Preserve any legacy per-site entries
	// unless the caller explicitly sends a replacement. Keep the removed
	// autofill flag intact for older builds that still read it.
	if req.ID != "" {
		for _, site := range d.store.Sites() {
			if site.ID == req.ID {
				previousBrowser = profile.SiteBrowserID(site)
				legacyAllowAutofill = site.AllowAutofill
				if len(req.AllowHosts) == 0 {
					req.AllowHosts = append([]string(nil), site.AllowHosts...)
				}
				break
			}
		}
	}
	req.AllowedPermissions = normalizePermissions(req.AllowedPermissions)
	req.LoginMode = normalizeLoginMode(req.LoginMode, req.KeepLogin)
	req.KeepLogin = req.LoginMode == "persist" || (req.LoginMode == "inherit" && d.settings.DefaultKeepLogin)
	if req.ID == "" {
		req.ID = newSiteID()
	}
	storeTunnelID := req.TunnelID
	if storeTunnelID == "" && browser.LegacyTunnelID != "" {
		storeTunnelID = browser.ID
	}
	if err := d.store.PutSite(profile.Site{
		ID: req.ID, Name: req.Name, TunnelID: storeTunnelID, BrowserID: browserID, URL: req.URL,
		KeepLogin:     req.KeepLogin,
		LoginMode:     req.LoginMode,
		AllowAutofill: legacyAllowAutofill,
		AllowHosts:    req.AllowHosts, AllowedPermissions: req.AllowedPermissions,
		AllowWebRTC: req.AllowWebRTC,
	}); err != nil {
		d.emitSiteSaveError(req.RequestID, "保存站点失败："+err.Error())
		return
	}
	d.refreshTunnelProxyAllow(browserID)
	d.updateTunnelTabPolicy(browserID)
	activePeers, applyErr := d.updateOpenTabPermissions(browserID, req.ID, browserpolicy.Origin(parsed), req.AllowedPermissions, req.AllowWebRTC)
	if previousBrowser != "" && previousBrowser != browserID {
		d.refreshTunnelProxyAllow(previousBrowser)
		d.updateTunnelTabPolicy(previousBrowser)
		oldPeers, err := d.updateOpenTabPermissions(previousBrowser, req.ID, "", nil, false)
		activePeers = activePeers || oldPeers
		applyErr = errors.Join(applyErr, err)
	}
	d.emitSiteList()
	d.emitRuntimeLists()
	d.emitSiteResult("site:saved", req.RequestID, req.ID, browserID, activePeers, applyErr, "站点已保存，但打开的标签未全部应用权限。请重新保存，或关闭并重开该浏览器。")
	go d.refreshTray()
}

func (d *desktopApp) emitSiteResult(event, requestID, siteID, browserID string, activePeers bool, applyErr error, warning string) {
	if d.app == nil {
		return
	}
	result := map[string]any{"requestId": requestID, "id": siteID, "browserId": browserID}
	if applyErr != nil {
		log.Printf("apply browser site permissions: %v", applyErr)
		result["warning"] = warning
	} else if activePeers {
		result["warning"] = "WebRTC 权限已撤回。请关闭该站点的已打开标签，以结束此前创建的连接。"
	}
	d.app.Event.Emit(event, result)
}

func (d *desktopApp) emitSiteSaveError(requestID, message string) {
	log.Printf("site save error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("site:save-error", map[string]any{"requestId": requestID, "message": message})
	}
}

func (d *desktopApp) onSiteDelete(event *application.CustomEvent) {
	req, ok := parseSiteDeleteRequest(event.Data)
	if !ok || req.ID == "" {
		d.emitSiteDeleteError(req.RequestID, "缺少站点 ID")
		return
	}
	if d.store == nil {
		d.emitSiteDeleteError(req.RequestID, "加密配置尚未解锁")
		return
	}
	var removed profile.Site
	if d.store != nil {
		for _, site := range d.store.Sites() {
			if site.ID == req.ID {
				removed = site
				break
			}
		}
	}
	if err := d.store.DeleteSite(req.ID); err != nil {
		d.emitSiteDeleteError(req.RequestID, "删除站点失败："+err.Error())
		return
	}
	browserID := profile.SiteBrowserID(removed)
	var applyErr error
	var activePeers bool
	if browserID != "" {
		d.refreshTunnelProxyAllow(browserID)
		d.updateTunnelTabPolicy(browserID)
		activePeers, applyErr = d.updateOpenTabPermissions(browserID, req.ID, "", nil, false)
	}
	d.emitSiteList()
	d.emitRuntimeLists()
	d.emitSiteResult("site:deleted", req.RequestID, req.ID, browserID, activePeers, applyErr, "站点已删除，但打开的标签未全部撤销权限。请关闭并重开该浏览器。")
	go d.refreshTray()
}

func (d *desktopApp) emitSiteDeleteError(requestID, message string) {
	log.Printf("site delete error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("site:delete-error", map[string]any{"requestId": requestID, "message": message})
	}
}

func (d *desktopApp) emitSiteError(message string) {
	log.Printf("site error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("site:error", map[string]string{"message": message})
	}
}

func newSiteID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "site-" + hex.EncodeToString([]byte(time.Now().String()))[:12]
	}
	return "site-" + hex.EncodeToString(raw[:])
}

func parseSiteSaveRequest(data any) (SiteSaveRequest, bool) {
	if req, ok := data.(SiteSaveRequest); ok {
		return req, true
	}
	m, ok := data.(map[string]any)
	if !ok {
		return SiteSaveRequest{}, false
	}
	keep, _ := m["keepLogin"].(bool)
	allowWebRTC, _ := m["allowWebRTC"].(bool)
	return SiteSaveRequest{
		ID: stringValue(m["id"]), RequestID: stringValue(m["requestId"]),
		Name: stringValue(m["name"]), TunnelID: stringValue(m["tunnelId"]),
		BrowserID: stringValue(m["browserId"]),
		URL:       stringValue(m["url"]), KeepLogin: keep,
		LoginMode:          stringValue(m["loginMode"]),
		AllowHosts:         stringSliceValue(m["allowHosts"]),
		AllowedPermissions: stringSliceValue(m["allowedPermissions"]),
		AllowWebRTC:        allowWebRTC,
	}, true
}

func parseSiteDeleteRequest(data any) (SiteDeleteRequest, bool) {
	if req, ok := data.(SiteDeleteRequest); ok {
		return req, true
	}
	m, ok := data.(map[string]any)
	if !ok {
		return SiteDeleteRequest{}, false
	}
	return SiteDeleteRequest{ID: stringValue(m["id"]), RequestID: stringValue(m["requestId"])}, true
}

func (d *desktopApp) forwardLogLines(lines <-chan string) {
	for line := range lines {
		event, ok := parseLogLine(line)
		if !ok {
			continue
		}
		d.logMu.Lock()
		d.logHistory = append(d.logHistory, event)
		if len(d.logHistory) > 300 {
			d.logHistory = append([]LogEvent(nil), d.logHistory[len(d.logHistory)-300:]...)
		}
		d.logMu.Unlock()
		if d.app != nil {
			d.app.Event.Emit("app:log", event)
		}
	}
}

func (d *desktopApp) logSnapshot() []LogEvent {
	if d.logPath != "" {
		if events := readLogTail(d.logPath, 300); len(events) > 0 {
			return events
		}
	}
	d.logMu.Lock()
	defer d.logMu.Unlock()
	return append([]LogEvent(nil), d.logHistory...)
}

func parseLogLine(line string) (LogEvent, bool) {
	text := strings.TrimSpace(line)
	if text == "" {
		return LogEvent{}, false
	}
	when := time.Now().Format("01/02 15:04:05")
	if len(text) > 20 && text[4] == '/' && text[7] == '/' && text[10] == ' ' && text[13] == ':' {
		when = strings.TrimSpace(text[5:19])
		text = strings.TrimSpace(text[20:])
	}
	if text == "" {
		return LogEvent{}, false
	}
	return LogEvent{
		Time:   when,
		Level:  logLevel(text),
		Source: logSource(text),
		Text:   text,
	}, true
}

func logLevel(text string) string {
	lower := strings.ToLower(text)
	lower = strings.ReplaceAll(lower, `error=""`, "")
	lower = strings.ReplaceAll(lower, "error=''", "")
	for _, marker := range []string{"error", "failed", "failure", "panic", "fatal", "失败", "错误", "超时", "拒绝", "阻断"} {
		if strings.Contains(lower, marker) {
			return "ERROR"
		}
	}
	for _, marker := range []string{"warn", "retrying", "重试", "警告", "blocked"} {
		if strings.Contains(lower, marker) {
			return "WARN"
		}
	}
	return "INFO"
}

func logSource(text string) string {
	prefix := text
	if i := strings.IndexAny(text, " :["); i >= 0 {
		prefix = text[:i]
	}
	switch {
	case prefix == "server", prefix == "route", prefix == "forward", prefix == "proxy":
		return prefix
	case prefix == "routeproxy":
		return "proxy"
	case strings.HasPrefix(text, "tunnel proxy"):
		return "network"
	case strings.HasPrefix(text, "tunnel "), strings.HasPrefix(text, "tunnel:"):
		return "tunnel"
	case prefix == "browserhost", prefix == "browser":
		return "browser"
	case strings.HasPrefix(text, "chain "):
		return "network"
	case strings.HasPrefix(text, "tray "):
		return "tray"
	case strings.HasPrefix(text, "portable"), strings.HasPrefix(text, "profile "):
		return "vault"
	case strings.HasPrefix(text, "site "), strings.HasPrefix(text, "domain prompt"):
		return "browser"
	default:
		return "app"
	}
}

func readLogTail(path string, maxLines int) []LogEvent {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	if maxLines <= 0 {
		maxLines = 300
	}
	ring := make([]LogEvent, 0, maxLines)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		event, ok := parseLogLine(scanner.Text())
		if !ok {
			continue
		}
		if len(ring) == maxLines {
			copy(ring, ring[1:])
			ring[len(ring)-1] = event
		} else {
			ring = append(ring, event)
		}
	}
	return ring
}
