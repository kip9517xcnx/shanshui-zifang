//go:build windows

package browserhost

import (
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/platform"
	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
)

const (
	toolBack = 1001 + iota
	toolForward
	toolReload
	toolNewTab
)

type browserTab struct {
	id             string
	name           string
	title          string
	url            string
	entryURL       string
	openingAddress string
	draft          *string // Unsubmitted EDIT text; never part of the session snapshot.
	blank          bool
	page           *Page
	home           bool
	state          PageState

	favicon        uintptr
	faviconPending bool
	faviconRetry   bool
	faviconQueued  bool
	faviconHandler *com.ICoreWebView2GetFaviconCompletedHandler
	closed         bool
}

type TunnelState struct {
	TunnelID     string
	TunnelName   string
	TabID        string
	TabName      string
	URL          string
	Status       string
	Loading      bool
	CanGoBack    bool
	CanGoForward bool
	Blocked      int64
	Closed       bool
	TabClosed    bool
	Tabs         []browserprotocol.TabSnapshot
	Window       *browserprotocol.WindowPlacement

	ClosedRestoreTab *browserprotocol.TabSnapshot
}

// CredentialSave is emitted only after the user explicitly clicks Save on the
// in-browser password prompt.
type CredentialSave struct {
	TunnelID string
	Site     string
	Host     string
	URL      string
	Username string
	Password string
}

type credentialPrompt struct {
	Site     string
	Host     string
	URL      string
	Username string
	Password string
}

type TunnelWindow struct {
	timeZone string
	host     *Host
	id       string
	name     string
	status   string

	window               *nativeWindow
	tabs                 []*browserTab
	active               int
	presentedTab         *browserTab
	nativeSelectionEpoch uint64
	nativeTabOrderDirty  bool
	onEvent              func(TunnelState)
	pendingPopups        []popupRequest
	processingPopups     bool
	pendingAddresses     []addressNavigation
	home                 browserprotocol.HomeData
	localOrigins         []string
	allowHosts           []string
	allowExternal        bool
	// disableDomainWhitelist mirrors the browser's switch for pages opened later
	// (start page, new tabs) in this window.
	disableDomainWhitelist bool

	starting             bool
	sessionPromptVisible bool
	restoringSession     bool
	pendingPresets       []*Page
	presetMotion         bool
	progressPixels       []uint32 // shared by the opening and closing marks
	closing              closingSurface
	homeError            string
	sessionRecorded      bool
	mullvadStartup       *mullvadLaunch

	dpi                uint32
	dark               bool
	theme              string
	focused            bool
	hoverTool          int
	pressedTool        int
	hoverTab           int
	hoverClose         int
	hoverScroll        int
	hoverWindow        int
	pressedWindow      int
	hoverCredential    int
	pressedCredential  int
	addressEditing     bool
	engineAddressBar   bool // current owner of the toolbar row
	addressOnFocus     string
	addressError       bool
	addressEdit        uintptr
	addressOldProc     uintptr
	addressFont        uintptr
	addressFontDPI     uint32
	addressBrush       uintptr
	addressBrushColor  uint32
	tooltipOverlay     uintptr
	tooltipKey         string
	tooltipText        string
	tooltipAnchor      rect
	tooltipTimerOn     bool
	noticeOverlay      uintptr
	overlayOffscreen   bool
	previewMaximized   bool
	credentialPrompt   *credentialPrompt
	credentialNotice   string
	credentialNoticeOK bool
	tabScroll          int32
	tabWheelRemainder  int32
	trackingMouse      bool
	dragTab            int
	dragStartX         int32
	dragX              int32
	dragY              int32
	dragActive         bool
	closed             bool

	faviconMu    sync.Mutex
	faviconQueue []*browserTab

	backDC        uintptr
	backBitmap    uintptr
	backOldBitmap uintptr
	backWidth     int32
	backHeight    int32
}

func (h *Host) OpenTunnel(id, name, status string) (*TunnelWindow, error) {
	return h.OpenTunnelWithOptions(id, name, status, PageOptions{})
}

// OpenTunnelWithOptions opens or updates a tunnel browser with start page
// content and local forward origins.
func (h *Host) OpenTunnelWithOptions(id, name, status string, opts PageOptions) (*TunnelWindow, error) {
	if id == "" {
		return nil, fmt.Errorf("tunnel id is empty")
	}
	if w := h.tunnelWindows[id]; w != nil && !w.closed {
		w.setHome(opts.Home, opts.LocalOrigins, opts.AllowHosts, opts.AllowExternal)
		w.setDisableDomainWhitelist(opts.DisableDomainWhitelist)
		w.setStatus(status)
		if h.visible {
			focusWindow(w.window.hwnd)
		}
		return w, nil
	}
	w, err := newTunnelWindow(h, id, name, status, opts)
	if err != nil {
		return nil, err
	}
	h.tunnelWindows[id] = w
	return w, nil
}

func (h *Host) OpenTunnelTab(id, tunnelName, siteName, url, status string, opts PageOptions) (*TunnelWindow, error) {
	w, err := h.OpenTunnelWithOptions(id, tunnelName, status, opts)
	if err != nil {
		return nil, err
	}
	if err := w.openTab(siteName, url, opts); err != nil {
		return nil, err
	}
	return w, nil
}

// UpdateTabPermissions applies a changed permission allowlist to an open tab.
func (h *Host) UpdateTabPermissions(id, siteID, origin string, permissions []string) error {
	if w := h.tunnelWindows[id]; w != nil {
		return w.UpdateTabPermissions(siteID, origin, permissions)
	}
	return nil
}

// UpdateTabPolicy replaces the whitelist of an open tab. Unknown tabs and the
// internal home tab are ignored.
func (h *Host) UpdateTabPolicy(id, siteName string, allowHosts []string) {
	w := h.tunnelWindows[id]
	if w == nil {
		return
	}
	w.UpdateTabPolicy(siteName, allowHosts)
}

func (h *Host) UpdateTunnelStatus(id, status string) {
	if w := h.tunnelWindows[id]; w != nil {
		w.setStatus(status)
	}
}

func (h *Host) ShowSessionPrompt(id string, count int) {
	if w := h.tunnelWindows[id]; w != nil {
		w.showSessionPrompt(count)
	}
}

func (h *Host) FinishSessionPrompt(id string) {
	if w := h.tunnelWindows[id]; w != nil {
		w.finishSessionPrompt()
	}
}

func (h *Host) ShowCredentialResult(tunnelID string, ok bool, message string) {
	if w := h.tunnelWindows[tunnelID]; w != nil {
		w.showCredentialNotice(message, ok)
	}
}

func (h *Host) CloseTunnel(id string) {
	if w := h.tunnelWindows[id]; w != nil {
		w.shutdown()
	}
}

func themeIsDark(theme string) bool {
	switch theme {
	case "dark":
		return true
	case "light":
		return false
	default:
		return systemUsesDarkMode()
	}
}

func normalizeTheme(theme string) string {
	switch theme {
	case "light", "dark":
		return theme
	default:
		return "system"
	}
}

func newTunnelWindow(h *Host, id, name, status string, opts PageOptions) (*TunnelWindow, error) {
	setTaskbarIdentity(id)
	var bounds *windowBounds
	if opts.Window != nil {
		bounds = &windowBounds{
			X: opts.Window.X, Y: opts.Window.Y,
			Width: opts.Window.Width, Height: opts.Window.Height,
			Maximized: opts.Window.Maximized,
		}
	}
	window, err := createChromeWindowWithBounds("山水·子房 · "+name, h.visible, bounds)
	if err != nil {
		return nil, err
	}
	smallIcon, largeIcon := applyTaskbarIcons(window.hwnd, id, name)
	window.onDestroy = func() {
		destroyTaskbarIcon(smallIcon)
		destroyTaskbarIcon(largeIcon)
	}
	theme := normalizeTheme(opts.Theme)
	w := &TunnelWindow{
		host: h, id: id, name: name, status: status, window: window, active: -1,
		onEvent: h.onTunnelState, home: opts.Home, timeZone: opts.TimeZone,
		starting:     status != "connected" && status != "local" && status != "",
		localOrigins: append([]string(nil), opts.LocalOrigins...),
		dpi:          getWindowDPI(window.hwnd), dark: themeIsDark(theme), theme: theme, focused: true,
		hoverTab: -1, hoverClose: -1, hoverScroll: -1, dragTab: -1,
	}
	w.allowHosts = append([]string(nil), opts.AllowHosts...)
	w.allowExternal = opts.AllowExternal
	w.disableDomainWhitelist = opts.DisableDomainWhitelist
	setTitleBarDark(window.hwnd, w.dark)
	setWindowRounded(window.hwnd)
	window.onClose = w.shutdown
	window.onSize = func(width, height int32) { w.layout() }
	window.onKeyDown = w.handleNativeShortcut
	window.onMessage = func(message, wparam, lparam uintptr) bool {
		if w.closed {
			switch message {
			case wmPaint, wmPrint, wmPrintClient, wmEraseBkgnd, wmNCCalcSize, wmDpiChanged:
				return w.handleChromeMessage(message, wparam, lparam)
			}
			return false
		}
		if message == 6 {
			w.activateMullvadWindow(wparam&0xffff != 0)
		}
		// EDIT can pass focus through the parent on its first click. Do not redirect
		// WM_SETFOCUS to Gecko; tab selection and content clicks already focus it.
		if message == wmAppPopup {
			w.processPendingPopups()
			return true
		}
		if message == wmAppFavicon {
			w.processFaviconQueue()
			return true
		}
		return w.handleChromeMessage(message, wparam, lparam)
	}
	window.onMessageResult = func(message, wparam, lparam uintptr) (uintptr, bool) {
		if message == wmNCHitTest {
			if w.closed {
				return htClient, true
			}
			return w.hitTest(lparam), true
		}
		if message == wmNCActivate {
			return w.handleNCActivate(wparam), true
		}
		if message == editWmCtlColorEdit {
			return w.addressEditBrush(wparam), true
		}
		return 0, false
	}
	refreshWindowFrame(window.hwnd)
	if h.visible && bounds == nil {
		w.sizeDefaultWindow()
	}
	w.layout()
	w.paintInitialBackground()

	if _, err := w.openHomeTab(); err != nil {
		w.releaseBackBuffer()
		window.destroy()
		return nil, err
	}
	w.ensureAddressEdit()
	w.layout()
	w.activateTab(0)
	w.updateWindowTitle()
	showChromeWindow(window.hwnd, h.visible, window.maximized)
	w.syncStatusNotice()
	return w, nil
}

func (w *TunnelWindow) sizeDefaultWindow() {
	hwnd := w.window.hwnd
	work, ok := monitorWorkArea(hwnd)
	if !ok {
		return
	}
	width := min(w.s(platform.DefaultWindowWidth), work.Right-work.Left)
	height := min(w.s(platform.DefaultWindowHeight), work.Bottom-work.Top)
	setWindowPos(hwnd, work.Left+(work.Right-work.Left-width)/2, work.Top+(work.Bottom-work.Top-height)/2, width, height)
}

func (w *TunnelWindow) emitWindowPlacement() {
	if w == nil || w.window == nil || w.window.hwnd == 0 || w.onEvent == nil {
		return
	}
	bounds, ok := currentWindowBounds(w.window.hwnd)
	if !ok {
		return
	}
	placement := browserprotocol.WindowPlacement{
		X: bounds.X, Y: bounds.Y, Width: bounds.Width, Height: bounds.Height,
		Maximized: bounds.Maximized,
	}
	w.onEvent(TunnelState{
		TunnelID: w.id, TunnelName: w.name, Status: w.status, Window: &placement,
	})
}

func (w *TunnelWindow) setTheme(theme string) {
	if w == nil {
		return
	}
	theme = normalizeTheme(theme)
	w.theme = theme
	w.dark = themeIsDark(theme)
	if w.window != nil {
		setTitleBarDark(w.window.hwnd, w.dark)
	}
	w.applyPageBackgrounds()
	w.syncNavigationAppearance()
	w.invalidateOverlays()
	invalidateWindow(w.addressEdit)
	w.invalidate()
}

func (h *Host) UpdateTunnelTheme(tunnelID, theme string) {
	if h == nil {
		return
	}
	if tunnelID != "" {
		if w := h.tunnelWindows[tunnelID]; w != nil {
			w.setTheme(theme)
		}
		return
	}
	for _, w := range h.tunnelWindows {
		w.setTheme(theme)
	}
}

func (w *TunnelWindow) setStatus(status string) {
	previous := w.status
	if previous == status {
		return
	}
	w.status = status
	if status == "connected" || status == "local" {
		w.starting = false
	}
	if status != "connected" && status != "local" {
		for _, tab := range w.tabs {
			if p := tab.page; p != nil && p.remote != nil && p.remote.state.Loading {
				p.remote.navigation.routeInterrupted = true
			}
		}
	}
	w.syncStatusNotice()
	w.refreshHome()
	w.positionAddressEdit()
	w.syncNavigationAppearance()
	w.invalidate()
	w.emitState()
}

func (w *TunnelWindow) showCredentialNotice(message string, ok bool) {
	if w == nil || w.closed {
		return
	}
	message = strings.TrimSpace(message)
	if message == "" {
		return
	}
	w.credentialNotice = message
	w.credentialNoticeOK = ok
	if w.window != nil && w.window.hwnd != 0 {
		procSetTimer.Call(w.window.hwnd, credentialNoticeTimer, 6000, 0)
	}
	w.invalidate()
}

func (w *TunnelWindow) clearCredentialNotice() {
	if w == nil || w.credentialNotice == "" {
		return
	}
	w.credentialNotice = ""
	w.credentialNoticeOK = false
	w.invalidate()
}

func (w *TunnelWindow) dismissCredentialPrompt() {
	if w == nil || w.credentialPrompt == nil {
		return
	}
	w.credentialPrompt.Password = ""
	w.credentialPrompt = nil
	w.hoverCredential = 0
	w.pressedCredential = 0
	w.layout()
	w.invalidate()
}

func (w *TunnelWindow) saveCredentialPrompt() {
	if w == nil || w.credentialPrompt == nil {
		return
	}
	prompt := w.credentialPrompt
	credential := CredentialSave{
		TunnelID: w.id, Site: prompt.Site, Host: prompt.Host, URL: prompt.URL,
		Username: prompt.Username, Password: prompt.Password,
	}
	prompt.Password = ""
	w.credentialPrompt = nil
	w.hoverCredential = 0
	w.pressedCredential = 0
	w.showCredentialNotice("正在保存密码…", true)
	w.layout()
	w.invalidate()
	if w.host != nil && w.host.onCredentialSave != nil {
		w.host.onCredentialSave(credential)
	}
}

func (w *TunnelWindow) setHome(home browserprotocol.HomeData, origins, allowHosts []string, allowExternal bool) {
	changed := !reflect.DeepEqual(w.home, home)
	w.home = home
	w.localOrigins = append([]string(nil), origins...)
	w.allowHosts = append([]string(nil), allowHosts...)
	w.allowExternal = allowExternal
	if changed {
		w.refreshHome()
	}
}

func tunnelStatusLabel(status string) string {
	if p, ok := strings.CutPrefix(status, "tor-connecting:"); ok {
		return "Tor 连接中 " + p + "%"
	}
	switch status {
	case "connected":
		return "已连接"
	case "connecting":
		return "连接中"
	case "initial-retry":
		return "正在重试连接"
	case "retrying":
		return "重连中"
	case "waiting":
		return "等待确认"
	case "failed":
		return "连接失败"
	case "stopped":
		return "未连接"
	case "local":
		return "仅本机"
	default:
		return status
	}
}

func (w *TunnelWindow) attachTabPage(page *Page) error {
	if err := w.host.ReparentPage(page, w.window); err != nil {
		w.host.ReleasePage(page)
		return err
	}
	page.SetDefaultBackgroundColor(w.backgroundRGB())
	w.bindTabShortcuts(page)
	return nil
}

func (w *TunnelWindow) createBlankTab() {
	w.tabs = append(w.tabs, &browserTab{
		id: fmt.Sprintf("tab-%d", len(w.tabs)), name: "新标签页", blank: true,
	})
	w.activateTab(len(w.tabs) - 1)
	w.beginAddressEdit()
}

func (w *TunnelWindow) openTabPage(tab *browserTab, opts PageOptions) error {
	opts.Identity = w.id
	opts.SkipInitialNavigate = true
	page, err := w.host.openPage(opts, false, w.window)
	if err != nil {
		return err
	}
	if w.closed || tab.closed {
		w.host.ReleasePage(page)
		return fmt.Errorf("浏览器标签已关闭")
	}
	if page.window != w.window {
		if err := w.attachTabPage(page); err != nil {
			return err
		}
	}
	tab.page = page
	w.bindContentTab(tab)
	page.SetBounds(w.contentRect())
	page.SetVisible(false)
	return nil
}

func isNavigableTabURL(raw string) bool {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return false
	}
	return !strings.HasPrefix(raw, addressPolicyOrigin)
}

func (w *TunnelWindow) openHomeTab() (*browserTab, error) {
	page, err := w.host.OpenHiddenWithOptions(PageOptions{
		SiteName: "__home__", Identity: w.id, URL: "http://127.0.0.1/", SkipInitialNavigate: true,
		AllowHosts: w.allowHosts, KeepLogin: true, AllowExternal: w.allowExternal,
		DisableDomainWhitelist: w.disableDomainWhitelist,
		LocalOrigins:           w.localOrigins,
	})
	if err != nil {
		return nil, fmt.Errorf("create home: %w", err)
	}
	if err := w.attachTabPage(page); err != nil {
		return nil, err
	}
	tab := &browserTab{id: "home", name: "起始页", page: page, home: true}
	page.onState = func(state PageState) {
		tab.state = state
		if w.active >= 0 && w.active < len(w.tabs) && w.tabs[w.active] == tab {
			w.updateControls()
		}
	}
	page.onClosed = nil
	if err := page.NavigateToString(w.homeHTML()); err != nil {
		w.host.ReleasePage(page)
		return nil, err
	}
	page.SetBounds(w.contentRect())
	page.SetVisible(false)
	w.tabs = append(w.tabs, tab)
	return tab, nil
}

func (w *TunnelWindow) refreshHome() {
	if w.sessionPromptVisible && !w.restoringSession {
		return
	}
	if w.closed || len(w.tabs) == 0 || w.tabs[0].home == false || w.tabs[0].page == nil {
		return
	}
	_ = w.tabs[0].page.NavigateToString(w.homeHTML())
	w.updateWindowTitle()
}

func (w *TunnelWindow) showHome() {
	w.refreshHome()
	if len(w.tabs) > 0 {
		w.activateTab(0)
	}
}

// showSessionPrompt replaces the start page with the session recovery card.
func (w *TunnelWindow) showSessionPrompt(count int) {
	if w == nil || w.starting || len(w.tabs) == 0 || !w.tabs[0].home || w.tabs[0].page == nil {
		return
	}
	w.sessionPromptVisible = true
	w.positionAddressEdit()
	_ = w.tabs[0].page.NavigateToString(sessionPromptHTML(w.name, count, w.dark))
	w.activateTab(0)
}

// finishSessionPrompt restores the normal start page after a decision.
func (w *TunnelWindow) finishSessionPrompt() {
	if !w.sessionPromptVisible {
		return
	}
	w.sessionPromptVisible = false
	w.refreshHome()
	w.positionAddressEdit()
	w.invalidate()
	if w.sessionRecorded {
		w.emitTabsSnapshot()
	}
}

type popupRequest struct {
	name  string
	url   string
	opts  PageOptions
	reuse bool
}

// queuePopup defers tab creation until the WebView2 NewWindowRequested
// callback has returned. Creating a controller inside that callback nests the
// message pump and can stall the page.
func (w *TunnelWindow) queuePopup(request popupRequest) {
	w.pendingPopups = append(w.pendingPopups, request)
	if w.window != nil && w.window.hwnd != 0 {
		procPostMessageW.Call(w.window.hwnd, wmAppPopup, 0, 0)
	}
}

func (w *TunnelWindow) processPendingPopups() {
	// Gecko startup pumps window messages. Finish the current open before
	// handling another popup that arrived during that wait.
	if w.processingPopups {
		return
	}
	w.processingPopups = true
	defer func() { w.processingPopups = false }()
	for len(w.pendingPopups) > 0 {
		if w.closed || w.browserOperationsPaused() {
			w.pendingPopups = nil
			return
		}
		popup := w.pendingPopups[0]
		w.pendingPopups = w.pendingPopups[1:]
		var err error
		if popup.reuse {
			err = w.openTab(popup.name, popup.url, popup.opts)
		} else {
			_, err = w.createTab(popup.name, popup.url, popup.opts)
		}
		if err != nil && !w.closed {
			w.host.recordBlocked(popup.url, "新标签打开失败")
		}
	}
}

func (w *TunnelWindow) openTab(name, url string, opts PageOptions) error {
	if w.browserOperationsPaused() {
		return fmt.Errorf("浏览器启动尚未完成")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "未命名标签"
	}
	for i, tab := range w.tabs {
		// A tab is identified by its logical entry URL, not its current page
		// URL. Different sites may legitimately share a display name; they must
		// stay separate tabs and survive session recovery independently.
		if !tab.home && tab.page != nil && tab.page.siteID == opts.SiteID && tab.name == name && tab.entryURL == url && tab.page.keepLogin == opts.KeepLogin && tab.page.allowWebRTC == opts.AllowWebRTC {
			tab.page.SetAllowHosts(opts.AllowHosts)
			tab.page.SetLocalOrigins(opts.LocalOrigins)
			tab.page.SetDisableDomainWhitelist(opts.DisableDomainWhitelist)
			if err := tab.page.SetPermissions(opts.Permissions); err != nil {
				return err
			}
			w.activateTab(i)
			if tab.closed || tab.page.isOpeningPreset() {
				return nil
			}
			if tab.url != url && url != "" {
				if err := tab.page.Navigate(url); err != nil {
					return err
				}
			}
			return nil
		}
	}
	if w.host.mullvadExecutable != "" {
		tab, err := w.addContentTab(name, url, opts)
		if err != nil {
			return err
		}
		w.beginPreset(tab)
		return nil
	}
	tab, err := w.createTab(name, url, opts)
	if tab != nil && tab.closed && !w.closed {
		return nil
	}
	return err
}

func (w *TunnelWindow) addContentTab(name, url string, opts PageOptions) (*browserTab, error) {
	opts.SiteName = name
	opts.URL = url
	tab := &browserTab{id: fmt.Sprintf("tab-%d", len(w.tabs)), name: name, entryURL: url}
	if err := w.openTabPage(tab, opts); err != nil {
		return nil, err
	}
	w.tabs = append(w.tabs, tab)
	return tab, nil
}

func (w *TunnelWindow) createTab(name, url string, opts PageOptions) (*browserTab, error) {
	previous := w.activeTab()
	tab, err := w.addContentTab(name, url, opts)
	if err != nil {
		return nil, err
	}
	page := tab.page
	err = page.Navigate(url)
	if w.closed || tab.closed {
		return tab, fmt.Errorf("浏览器标签已关闭")
	}
	index := slices.Index(w.tabs, tab)
	if err != nil {
		if w.restoringSession && page.useMullvad {
			// Keep the original entry in the strip and in the next snapshot.
			// Closing it explicitly or retrying the failed GET uses normal tab UI.
			tab.url = url
			page.showLoadFailure(url, true, engineUnavailable, err)
			return tab, err
		}
		w.removeTab(index, false)
		return nil, err
	}
	if !w.restoringSession && w.activeTab() == previous {
		w.activateTab(index)
	}
	page.notifyState()
	return tab, nil
}

func (w *TunnelWindow) bindContentTab(tab *browserTab) {
	page := tab.page
	page.onState = func(state PageState) {
		wasLoading := tab.state.Loading
		tab.state = state
		if isNavigableTabURL(state.URL) && state.URL != tab.url {
			tab.url = state.URL
			tab.blank = false
			w.emitTabsSnapshot()
		}
		if wasLoading && !state.Loading {
			w.queueFavicon(tab)
		}
		if w.activeTab() == tab {
			w.updateControls()
		}
	}
	page.onFavicon = func() { w.queueFavicon(tab) }
	page.onTitle = func(title string) { w.setTabTitle(tab, title) }
}

// emitTabsSnapshot records actual document addresses, including query strings
// and fragments. A batch of restored tabs publishes only after it finishes.
func (w *TunnelWindow) emitTabsSnapshot() {
	if w.onEvent == nil || w.browserOperationsPaused() {
		return
	}
	tabs := make([]browserprotocol.TabSnapshot, 0, len(w.tabs))
	for _, tab := range w.tabs {
		if tab.home || tab.page == nil || tab.url == "" {
			continue
		}
		tabs = append(tabs, browserprotocol.TabSnapshot{
			SiteID: tab.page.siteID, Name: tab.name, URL: tab.url, KeepLogin: tab.page.keepLogin,
		})
	}
	w.sessionRecorded = true
	w.onEvent(TunnelState{TunnelID: w.id, TunnelName: w.name, Status: w.status, Tabs: tabs})
}

func (w *TunnelWindow) moveTab(from, to int) {
	if w == nil || from <= 0 || to <= 0 || from >= len(w.tabs) || to >= len(w.tabs) || from == to {
		return
	}
	tab := w.tabs[from]
	w.tabs = append(w.tabs[:from], w.tabs[from+1:]...)
	w.tabs = append(w.tabs[:to], append([]*browserTab{tab}, w.tabs[to:]...)...)
	active := w.active
	if active == from {
		active = to
	} else if from < active && to >= active {
		active--
	} else if from > active && to <= active {
		active++
	}
	w.active = active
	w.nativeTabOrderDirty = true
	w.emitTabsSnapshot()
	w.ensureTabVisible(active)
	w.invalidate()
}

func (w *TunnelWindow) closeTab(index int) {
	w.removeTab(index, true)
}

func (w *TunnelWindow) removeTab(index int, recordClosure bool) {
	if index < 0 || index >= len(w.tabs) {
		return
	}
	tab := w.tabs[index]
	if tab.home {
		return
	}
	wasActive := w.activeTab() == tab
	if wasActive {
		w.endAddressEdit()
	}
	w.tabs = slices.Delete(w.tabs, index, index+1)
	if index < w.active {
		w.active--
	}
	w.active = max(0, min(w.active, len(w.tabs)-1))
	w.finishTabRemoval([]*browserTab{tab}, recordClosure, wasActive)
}

// Publish the surviving tabs before the first renderer teardown, which can
// dispatch other window messages. Bulk menu commands publish one snapshot.
func (w *TunnelWindow) finishTabRemoval(removed []*browserTab, recordClosure, activate bool) {
	w.nativeTabOrderDirty = true
	selected := w.activeTab()
	w.hoverTab, w.hoverClose, w.hoverScroll = -1, -1, -1
	w.invalidate()
	for _, tab := range slices.Backward(removed) {
		w.faviconMu.Lock()
		tab.closed = true
		w.faviconMu.Unlock()
		w.clearTabFavicon(tab)
		page := tab.page
		if page != nil {
			page.onClosed, page.onState, page.onTitle, page.onFavicon = nil, nil, nil, nil
		}
		if w.onEvent != nil {
			state := TunnelState{TunnelID: w.id, TunnelName: w.name, TabName: tab.name, TabClosed: true, Status: w.status}
			if recordClosure && w.restoringSession && page != nil {
				state.ClosedRestoreTab = &browserprotocol.TabSnapshot{SiteID: page.siteID, Name: tab.name, URL: tab.entryURL, KeepLogin: page.keepLogin}
			}
			w.onEvent(state)
		}
	}
	w.emitTabsSnapshot()
	// Closing the selected tab can make Gecko pick a different document in
	// the same session. Hide the departing surface before teardown pumps input;
	// the host may have chosen home or a different profile as the successor.
	if previous := w.presentedTab; previous != nil && previous.closed {
		w.presentedTab = nil
		if previous.page != nil {
			_ = previous.page.SetVisible(false)
		}
	}
	for _, tab := range slices.Backward(removed) {
		w.host.ReleasePage(tab.page)
	}
	if w.closed || w.activeTab() != selected {
		return
	}
	if activate {
		w.activateTab(w.active)
	} else {
		w.ensureTabVisible(w.active)
		w.updateControls()
	}
}

func (w *TunnelWindow) tabPageOptions(tab *browserTab) PageOptions {
	var opts PageOptions
	if tab.page != nil {
		opts = tab.page.childTabOptions()
	}
	opts.SiteName, opts.Identity, opts.URL = tab.name, w.id, tab.url
	return opts
}

func (w *TunnelWindow) duplicateTab(index int) {
	if index <= 0 || index >= len(w.tabs) {
		return
	}
	source := w.tabs[index]
	if source == nil || source.home || source.page == nil || source.url == "" {
		return
	}
	name := strings.TrimSpace(source.name)
	if name == "" {
		name = "未命名标签"
	}
	if _, err := w.createTab(name, source.url, w.tabPageOptions(source)); err != nil {
		w.host.recordBlocked(source.url, "复制标签失败")
		return
	}
	newIndex := len(w.tabs) - 1
	target := index + 1
	if target < newIndex {
		w.moveTab(newIndex, target)
	}
	w.activateTab(target)
}

func (w *TunnelWindow) closeOtherTabs(index int) {
	if index <= 0 || index >= len(w.tabs) {
		return
	}
	w.closeSiblingTabs(index, 1)
}

func (w *TunnelWindow) closeTabsToRight(index int) {
	if index < 0 || index >= len(w.tabs) {
		return
	}
	w.closeSiblingTabs(index, index)
}

// Keep the prefix preceding first and the tab chosen in the menu. Close
// every other tab in that suffix without activating intermediate pages.
func (w *TunnelWindow) closeSiblingTabs(index, first int) {
	if len(w.tabs)-first == 1 {
		w.activateTab(index)
		return
	}
	w.endAddressEdit()
	target := w.tabs[index]
	removed := slices.Clone(w.tabs[first:])
	removed = slices.Delete(removed, index-first, index-first+1)
	w.tabs[first] = target
	w.tabs = slices.Delete(w.tabs, first+1, len(w.tabs))
	w.active = first
	w.finishTabRemoval(removed, true, true)
}

func (w *TunnelWindow) activateTab(index int) {
	if index < 0 || index >= len(w.tabs) {
		return
	}
	w.endAddressEdit()
	w.active = index
	w.syncPresetTimer()
	w.ensureTabVisible(index)
	active := w.tabs[index]
	// A Gecko window displays one selected document for its profile. Switching
	// between two such tabs leaves the same native surface on screen. Across
	// profiles or internal pages, only the previously presented surface hides.
	if previous := w.presentedTab; previous != nil && previous != active && previous.page != nil && !previous.page.closed.Load() {
		if !previous.page.sharesVisibleGecko(active.page) {
			w.presentedTab = nil
			_ = previous.page.SetVisible(false)
		}
	}
	if active.page != nil {
		_ = active.page.SetBounds(w.contentRect())
		if err := active.page.SetVisible(true); err != nil && !active.page.closed.Load() && active.page.remote != nil && !active.page.internalPage {
			active.page.showLoadFailure(active.page.URL, active.page.lastGet, engineUnavailable, err)
		}
		// Selecting Gecko pumps native messages. Do not undo a newer tab or EDIT focus.
		if w.closed || w.activeTab() != active {
			return
		}
		if !w.addressEditing {
			active.page.focusContent()
		}
	}
	w.presentedTab = active
	w.updateControls()
	if active.page == nil && w.host.visible && windowIsVisible(w.addressEdit) {
		w.focusAddressEdit()
		procSendMessageW.Call(w.addressEdit, editEmSetSel, ^uintptr(0), ^uintptr(0))
	}
	w.updateWindowTitle()
	w.clearTooltipHover()
}

func (w *TunnelWindow) activeTab() *browserTab {
	if w.active < 0 || w.active >= len(w.tabs) {
		return nil
	}
	return w.tabs[w.active]
}

// tabDisplayTitle prefers the live document title and falls back to the logical
// site name so labels never go blank while a page is loading.
func tabDisplayTitle(tab *browserTab) string {
	if tab == nil {
		return ""
	}
	if tab.home {
		return "起始页"
	}
	if tab.page.isOpeningPreset() {
		return tab.name
	}
	if tab.openingAddress != "" {
		return "正在打开：" + addressTabName(tab.openingAddress)
	}
	if title := strings.TrimSpace(tab.title); title != "" {
		return title
	}
	return tab.name
}

func (w *TunnelWindow) chromeTitle() string {
	if title, _, _ := w.homeProgress(); title != "" {
		return title
	}
	if tab := w.activeTab(); tab != nil {
		if tab.home && w.sessionPromptVisible {
			return "会话恢复"
		}
		if title := tabDisplayTitle(tab); title != "" {
			return title
		}
	}
	return w.name
}

// brandLabel is the fixed window identity. Page titles belong to the tab strip
// and the native window title; they must not move the brand or its width.
func (w *TunnelWindow) brandLabel() string {
	return "山水·子房 · " + w.name
}

// setTabTitle applies a document title to the tab label and, when the tab is
// active, to the window title.
func (w *TunnelWindow) setTabTitle(tab *browserTab, title string) {
	if w == nil || tab == nil {
		return
	}
	title = strings.TrimSpace(title)
	if tab.title == title {
		return
	}
	tab.title = title
	if w.activeTab() == tab {
		w.updateWindowTitle()
	}
	w.invalidate()
}

func (w *TunnelWindow) UpdateTabPolicy(name string, allowHosts []string) {
	for _, tab := range w.tabs {
		if !tab.home && tab.page != nil && tab.name == name {
			tab.page.SetAllowHosts(allowHosts)
			return
		}
	}
}

func (w *TunnelWindow) UpdateTabPermissions(siteID, origin string, permissions []string) error {
	var firstErr error
	// Engine calls pump window messages: visit a snapshot, not a changing tab strip.
	for _, tab := range slices.Clone(w.tabs) {
		if tab.closed || tab.page == nil || siteID == "" || tab.page.siteID != siteID {
			continue
		}
		// The tab still represents its original document. Changing the preset URL
		// must revoke its old grant, not authorize the old origin with the new settings.
		values := permissions
		if tab.page.permissionOrigin != origin {
			values = nil
		}
		if err := tab.page.SetPermissions(values); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// UpdateTunnelPolicy applies the browser-level whitelist, local forward origins,
// domain-check switch and start page content to every tab, including the start page.
func (w *TunnelWindow) UpdateTunnelPolicy(allowHosts, localOrigins []string, home browserprotocol.HomeData, disableDomainWhitelist bool) {
	w.allowHosts = append([]string(nil), allowHosts...)
	w.localOrigins = append([]string(nil), localOrigins...)
	w.home = home
	for _, tab := range w.tabs {
		if tab.page != nil {
			tab.page.SetAllowHosts(allowHosts)
			tab.page.SetLocalOrigins(localOrigins)
		}
	}
	w.setDisableDomainWhitelist(disableDomainWhitelist)
	w.refreshHome()
}

// setDisableDomainWhitelist applies the browser's domain-check switch to the
// window and every open page. Pages without external access ignore it.
func (w *TunnelWindow) setDisableDomainWhitelist(off bool) {
	w.disableDomainWhitelist = off
	for _, tab := range w.tabs {
		if tab.page != nil {
			tab.page.SetDisableDomainWhitelist(off)
		}
	}
}

func (w *TunnelWindow) CloseTabByName(name string) {
	for i, tab := range w.tabs {
		if !tab.home && tab.name == name {
			w.closeTab(i)
			return
		}
	}
}

func (w *TunnelWindow) ActivateTabByName(name string) {
	for i, tab := range w.tabs {
		if !tab.home && tab.name == name {
			w.activateTab(i)
			return
		}
	}
}

func (w *TunnelWindow) NavBack() {
	if w.browserOperationsPaused() {
		return
	}
	if tab := w.activeTab(); tab != nil {
		_ = tab.page.GoBack()
	}
}

func (w *TunnelWindow) NavForward() {
	if w.browserOperationsPaused() {
		return
	}
	if tab := w.activeTab(); tab != nil {
		_ = tab.page.GoForward()
	}
}

func (w *TunnelWindow) NavReload() {
	if w.browserOperationsPaused() {
		return
	}
	if tab := w.activeTab(); tab != nil && tab.page != nil {
		_ = tab.page.Reload()
	}
}

func (w *TunnelWindow) NavStop() {
	if w.browserOperationsPaused() {
		return
	}
	if tab := w.activeTab(); tab != nil {
		_ = tab.page.Stop()
	}
}

func (w *TunnelWindow) CloseActiveTab() {
	w.closeTab(w.active)
}

func (w *TunnelWindow) updateControls() {
	if w.activeTab() == nil {
		return
	}
	w.syncAddressEdit()
	w.invalidate()
	w.emitState()
}

func (w *TunnelWindow) emitState() {
	if w.closed || w.onEvent == nil {
		return
	}
	tab := w.activeTab()
	state := TunnelState{
		TunnelID: w.id, TunnelName: w.name, Status: w.status,
		Blocked: w.host.BlockedCount(),
	}
	if tab != nil {
		state.TabID = tab.id
		state.TabName = tab.name
		state.URL = tab.page.Source()
		if state.URL == "" {
			state.URL = tab.url
		}
		state.Loading = tab.state.Loading
		state.CanGoBack = tab.state.CanGoBack
		state.CanGoForward = tab.state.CanGoForward
	}
	w.onEvent(state)
}

func (w *TunnelWindow) layout() {
	if w.window == nil {
		return
	}
	if w.closed {
		w.sizeClosingSurface()
		return
	}
	if tab := w.activeTab(); tab != nil && tab.page != nil {
		_ = tab.page.SetBounds(w.contentRect())
	}
	w.ensureTabVisible(w.active)
	w.clearTooltipHover()
	w.syncStatusNotice()
	w.positionAddressEdit()
	w.invalidate()
}

func (w *TunnelWindow) onCommand(command int) {
	if w.browserOperationsPaused() {
		return
	}
	tab := w.activeTab()
	switch command {
	case toolBack:
		if tab != nil && tab.page != nil {
			_ = tab.page.GoBack()
		}
	case toolForward:
		if tab != nil && tab.page != nil {
			_ = tab.page.GoForward()
		}
	case toolReload:
		if tab != nil && tab.page != nil {
			if tab.state.Loading {
				_ = tab.page.Stop()
			} else {
				_ = tab.page.Reload()
			}
		}
	case toolNewTab:
		w.createBlankTab()
	}
}

const homeOpenMarker = "http://127.0.0.1/__shanshui_open"

// homeAllowsURL checks the main-process-provided start page data directly.
// This keeps start-page bookmarks working even if the live page policy was
// created before the bookmark was added.
func (w *TunnelWindow) homeAllowsURL(target string) bool {
	if w == nil {
		return false
	}
	for _, link := range w.home.Bookmarks {
		if link.URL == target {
			return true
		}
	}
	for _, link := range w.home.Forwards {
		if link.URL == target {
			return true
		}
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	for _, host := range w.home.Whitelist {
		if browserpolicy.NewRule(host).Allows(parsed.Hostname()) {
			return true
		}
	}
	return false
}

func htmlEscape(value string) string {
	replacer := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")
	return replacer.Replace(value)
}
