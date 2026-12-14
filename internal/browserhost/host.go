//go:build windows

package browserhost

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"github.com/wailsapp/go-webview2/pkg/combridge"
	"github.com/wailsapp/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

const (
	env10IID = "{ee0eb9df-6f12-46ce-b53f-3f47b9c928e0}"
)

type envHandler struct {
	ch chan *com.ICoreWebView2Environment
}

func (h *envHandler) EnvironmentCompleted(code webviewloader.HRESULT, env *combridge.IUnknownImpl) webviewloader.HRESULT {
	if env == nil {
		h.ch <- nil
		return webviewloader.HRESULT(windows.S_OK)
	}
	p := (*com.ICoreWebView2Environment)(unsafe.Pointer(env))
	p.AddRef()
	h.ch <- p
	return webviewloader.HRESULT(windows.S_OK)
}

type controllerResult struct {
	controller *com.ICoreWebView2Controller
	hr         uintptr
}

// WebView2 keeps this callback beyond the COM call, including after a wait
// times out. Keep the pinned Go object reachable while COM owns a reference.
var controllerCallbacks sync.Map

type controllerHandler struct {
	handler   *com.ICoreWebView2CreateCoreWebView2ControllerCompletedHandler
	pinner    runtime.Pinner
	refs      atomic.Uint32
	result    controllerResult
	completed bool
	abandoned bool
}

func newControllerHandler() *controllerHandler {
	h := &controllerHandler{}
	h.handler = com.NewICoreWebView2CreateCoreWebView2ControllerCompletedHandler(h)
	h.refs.Store(1)
	h.pinner.Pin(h.handler)
	controllerCallbacks.Store(h.handler, h)
	return h
}

func (h *controllerHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *controllerHandler) AddRef() uintptr {
	return uintptr(h.refs.Add(1))
}

func (h *controllerHandler) Release() uintptr {
	refs := h.refs.Add(^uint32(0))
	if refs == 0 {
		h.pinner.Unpin()
		controllerCallbacks.Delete(h.handler)
	}
	return uintptr(refs)
}

func (h *controllerHandler) CreateCoreWebView2ControllerCompleted(errorCode uintptr, controller *com.ICoreWebView2Controller) uintptr {
	// WebView2 invokes the completion on the same STA that pumps the wait.
	if h.abandoned {
		return 0
	}
	if controller != nil {
		controller.AddRef()
	}
	h.result = controllerResult{controller: controller, hr: errorCode}
	h.completed = true
	return 0
}

type Page struct {
	useMullvad         bool
	presetStarted      time.Time
	presetDeadline     time.Time
	launch             *mullvadLaunch
	remote             *mullvadPage
	window             *nativeWindow
	ownsWindow         bool
	controller         *com.ICoreWebView2Controller
	webview            *com.ICoreWebView2
	env                *com.ICoreWebView2Environment
	host               *Host
	profile            string
	siteID             string
	permissionOrigin   string
	siteName           string
	tunnelID           string
	keepLogin          bool
	allowWebRTC        bool
	allowExternal      bool
	allowHosts         []string
	permissions        []string
	localOrigins       []string
	allowedPermissions map[string]bool
	pendingURL         string
	pendingHost        string
	domainChoiceSent   bool
	allowNextHost      string
	URL                string
	lastNavigationURL  string
	failure            *pageLoadFailure
	lastGet            bool
	internalPage       bool
	closed             atomic.Bool
	loading            atomic.Bool
	policy             *NavigationPolicy
	onClosed           func()
	onState            func(PageState)
	navHandler         *com.ICoreWebView2NavigationStartingEventHandler
	navDoneHandler     *com.ICoreWebView2NavigationCompletedEventHandler
	sourceHandler      *com.ICoreWebView2SourceChangedEventHandler
	faviconHandler     *com.ICoreWebView2FaviconChangedEventHandler
	titleHandler       *com.ICoreWebView2DocumentTitleChangedEventHandler
	shortcutHandler    *com.ICoreWebView2AcceleratorKeyPressedEventHandler
	shortcutToken      com.EventRegistrationToken
	onFavicon          func()
	onTitle            func(string)
	resourceHandler    *com.ICoreWebView2WebResourceRequestedEventHandler
	newWindowHandler   *com.ICoreWebView2NewWindowRequestedEventHandler
	permissionHandler  *com.ICoreWebView2PermissionRequestedEventHandler
	downloadHandler    *com.ICoreWebView2DownloadStartingEventHandler
	contextMenuHandler *com.ICoreWebView2ContextMenuRequestedEventHandler
	saveAsHandler      *com.ICoreWebView2SaveAsUIShowingEventHandler
	saveGrant          saveGrant
	dialogHandler      *com.ICoreWebView2ScriptDialogOpeningEventHandler
	certificateHandler *com.ICoreWebView2ServerCertificateErrorDetectedEventHandler
	basicAuthHandler   *com.ICoreWebView2BasicAuthenticationRequestedEventHandler
	injectionHandler   *com.ICoreWebView2AddScriptToExecuteOnDocumentCreatedCompletedHandler
	webview4           *com.ICoreWebView2_4
	webview10          *com.ICoreWebView2_10
	webview14          *com.ICoreWebView2_14
	webview15          *com.ICoreWebView2_15
	webview18          *com.ICoreWebView2_18
	webview11          *com.ICoreWebView2_11
	webview25          *com.ICoreWebView2_25
	externalScheme     *com.ICoreWebView2LaunchingExternalUriSchemeEventHandler
	webMessageHandler  *com.ICoreWebView2WebMessageReceivedEventHandler
}

type PageState struct {
	URL          string
	Loading      bool
	CanGoBack    bool
	CanGoForward bool
}

// DomainPrompt describes a top-level navigation to a host outside the page's
// allowlist. The management UI decides whether to allow it once, add it to the
// site whitelist permanently, or deny it.
type DomainPrompt struct {
	TunnelID string
	SiteName string
	Host     string
	URL      string
}

func (p *Page) notifyState() {
	if p != nil && p.remote != nil && !p.internalPage && !p.closed.Load() {
		if p.onState != nil {
			p.onState(p.remote.state)
		}
		return
	}
	if p == nil || p.onState == nil || p.webview == nil || p.closed.Load() {
		return
	}
	state := PageState{Loading: p.loading.Load()}
	if source, err := p.webview.GetSource(); err == nil && source != "" {
		state.URL = source
	}
	if back, err := p.webview.GetCanGoBack(); err == nil {
		state.CanGoBack = back
	}
	if forward, err := p.webview.GetCanGoForward(); err == nil {
		state.CanGoForward = forward
	}
	if p.internalPage && p.remote != nil {
		state.CanGoBack = p.pendingURL == "" && p.remote.documentURL != ""
		state.CanGoForward = false
	}
	p.onState(state)
}

func (p *Page) showBlocked(target, reason string) {
	if p == nil || p.closed.Load() {
		return
	}
	p.internalPage = true
	_ = p.NavigateToString(blockPageHTML(target, reason, p.darkChrome()))
}

func (p *Page) Closed() bool {
	return p != nil && p.closed.Load()
}

func (p *Page) markClosed() {
	if p == nil || p.closed.Swap(true) {
		return
	}
	if p.onClosed != nil {
		p.onClosed()
		return
	}
	if p.host != nil && p.host.onSiteClosed != nil {
		p.host.onSiteClosed(p.profile)
	}
}

func (p *Page) SetBounds(bounds com.RECT) error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.remote != nil {
		frame := mullvad.Bounds(bounds)
		if p.remote.session.Interactive() && p.host != nil {
			if w := p.host.tunnelWindows[p.tunnelID]; w != nil {
				frame.Top -= w.toolbarHeight()
			}
		}
		p.remote.session.SetBounds(frame)
	}
	if p.controller != nil {
		return p.controller.PutBounds(bounds)
	}
	return nil
}

func (p *Page) SetVisible(visible bool) error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.isOpeningPreset() {
		visible = false
	}
	if visible && p.host != nil {
		if w := p.host.tunnelWindows[p.tunnelID]; w != nil {
			// Entering or leaving an internal page changes which window owns input.
			defer w.syncNavigationAppearance()
			defer w.syncAddressEdit()
			if w.noticeOverlay != 0 {
				// A newly attached renderer can move ahead of the notice in the child Z order.
				defer w.syncStatusNotice()
			}
		}
	}
	if remote := p.remote; remote != nil {
		if visible && !p.internalPage {
			if err := p.activateMullvad(); err != nil {
				return err
			}
			if p.closed.Load() || p.remote != remote {
				return fmt.Errorf("page is closed")
			}
			if w := p.host.tunnelWindows[p.tunnelID]; w != nil && (w.activeTab() == nil || w.activeTab().page != p) {
				return nil
			}
		}
		if err := remote.session.Show(remote.context, visible && !p.internalPage); err != nil {
			return err
		}
		visible = visible && p.internalPage
	}
	if p.controller != nil {
		return p.controller.PutIsVisible(visible)
	}
	return nil
}

func (p *Page) SetDefaultBackgroundColor(red, green, blue uint8) {
	if p == nil || p.controller == nil {
		return
	}
	controller2 := p.controller.GetICoreWebView2Controller2()
	if controller2 == nil {
		return
	}
	defer controller2.Vtbl.Release.Call(uintptr(unsafe.Pointer(controller2)))
	_ = controller2.PutDefaultBackgroundColor(com.COREWEBVIEW2_COLOR{A: 255, R: red, G: green, B: blue})
}

func (p *Page) GoBack() error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.remote != nil {
		return p.mullvadHistory(-1)
	}
	if p.webview == nil {
		return fmt.Errorf("page has no active document")
	}
	return p.webview.GoBack()
}

func (p *Page) GoForward() error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.remote != nil {
		return p.mullvadHistory(1)
	}
	if p.webview == nil {
		return fmt.Errorf("page has no active document")
	}
	return p.webview.GoForward()
}

func (p *Page) Reload() error {
	if p.isOpeningPreset() {
		return nil
	}
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.failure != nil {
		p.retryLastNavigation()
		return nil
	}
	if p.remote != nil {
		if p.internalPage {
			return nil
		}
		return p.navigateMullvad(p.lastNavigationURL, true)
	}
	if p.webview == nil {
		return fmt.Errorf("page has no active document")
	}
	return p.webview.Reload()
}

func (p *Page) Stop() error {
	if p.isOpeningPreset() {
		return nil
	}
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.remote != nil {
		return p.stopMullvad()
	}
	if p.webview == nil {
		return fmt.Errorf("page has no active document")
	}
	return p.webview.Stop()
}

func (p *Page) Source() string {
	if p != nil && p.failure != nil {
		return p.failure.url
	}
	if p != nil && p.remote != nil && !p.internalPage {
		return p.remote.state.URL
	}
	if p == nil || p.webview == nil {
		return ""
	}
	if source, err := p.webview.GetSource(); err == nil {
		return source
	}
	return p.URL
}

func (p *Page) Navigate(url string) error {
	if p != nil && p.useMullvad && !p.closed.Load() {
		retry := p.failure != nil && p.failure.canRetry && p.failure.url == url && p.remote != nil
		return p.navigateMullvad(url, retry)
	}
	if p == nil || p.webview == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	p.URL = url
	if err := p.webview.Navigate(url); err != nil {
		return err
	}
	return nil
}

func (p *Page) NavigateToString(html string) error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.remote != nil {
		p.internalPage = true
		p.invalidateGeckoTabOrder()
		p.remote.session.Show(p.remote.context, false)
	}
	if p.webview == nil {
		if !p.useMullvad || p.window == nil {
			return fmt.Errorf("page is closed")
		}
		if err := p.host.initWebView(p); err != nil {
			return err
		}
		if window := p.host.tunnelWindows[p.tunnelID]; window != nil {
			p.SetDefaultBackgroundColor(window.backgroundRGB())
			window.bindTabShortcuts(p)
			_ = p.SetBounds(window.contentRect())
		}
	}
	err := p.webview.NavigateToString(html)
	if err == nil && p.endPresetOpening() {
		return nil
	}
	if p.window != nil {
		if window := p.host.tunnelWindows[p.tunnelID]; window != nil && window.activeTab() != nil && window.activeTab().page == p {
			_ = p.SetVisible(true)
		}
	}
	return err
}

// SetAllowHosts updates the page whitelist without recreating the tab.
func (p *Page) SetAllowHosts(hosts []string) {
	if p == nil || p.policy == nil {
		return
	}
	p.allowHosts = append([]string(nil), hosts...)
	p.policy.SetAllowHosts(hosts)
}

// childTabOptions clones the current tab's policy for a popup opened from it.
func (p *Page) childTabOptions() PageOptions {
	return PageOptions{
		SiteID: p.siteID, PermissionOrigin: p.permissionOrigin,
		AllowHosts:             append([]string(nil), p.allowHosts...),
		KeepLogin:              p.keepLogin,
		Permissions:            append([]string(nil), p.permissions...),
		AllowWebRTC:            p.allowWebRTC,
		AllowExternal:          p.allowExternal,
		DisableDomainWhitelist: p.domainWhitelistDisabled(),
		LocalOrigins:           append([]string(nil), p.localOrigins...),
	}
}

// SetDisableDomainWhitelist switches domain checks off or on for an open page.
// Pages without external access keep their fail-closed policy.
func (p *Page) SetDisableDomainWhitelist(off bool) {
	if p == nil || p.policy == nil {
		return
	}
	p.policy.SetAllowAll(off && p.allowExternal)
}

// domainWhitelistDisabled reports the page's current switch state, so popups
// and reopened tabs inherit it.
func (p *Page) domainWhitelistDisabled() bool {
	if p == nil || p.policy == nil {
		return false
	}
	return p.policy.AllowAll()
}

// SetLocalOrigins updates the tunnel's allowed local forward origins.
func (p *Page) SetLocalOrigins(origins []string) {
	if p == nil || p.policy == nil {
		return
	}
	p.localOrigins = append([]string(nil), origins...)
	p.policy.SetLocalOrigins(origins)
}

// ResolveDomainPrompt applies the user's decision to the pending top-level
// navigation. Permanent allows extend the live page policy; persistence of the
// site whitelist is the management process's responsibility.
func (p *Page) ResolveDomainPrompt(url string, allow, permanent bool) error {
	if p == nil || p.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if p.pendingURL != url {
		return fmt.Errorf("no pending prompt for %s", url)
	}
	host := p.pendingHost
	p.pendingURL = ""
	p.pendingHost = ""
	p.domainChoiceSent = false
	if !allow {
		if p.host != nil {
			p.host.recordBlocked(url, "用户拒绝访问此域名")
		}
		p.showBlocked(url, "用户拒绝访问此域名")
		return nil
	}
	if permanent {
		p.policy.AddAllowHost(host)
	}
	p.allowNextHost = host
	if err := p.Navigate(url); err != nil {
		p.allowNextHost = ""
		return err
	}
	return nil
}

func (p *Page) showDomainPrompt(target, host string) {
	p.showPromptPage(target, host)
	if p == nil || p.host == nil {
		return
	}
	if window := p.host.tunnelWindows[p.tunnelID]; window != nil && !window.addressEditing {
		if tab := window.activeTab(); tab != nil && tab.page == p {
			p.focusContent()
		}
	}
}

func (p *Page) showPromptPage(target, host string) {
	if p == nil || p.closed.Load() {
		return
	}
	p.domainChoiceSent = false
	p.internalPage = true
	_ = p.NavigateToString(domainPromptHTML(target, host, p.darkChrome()))
}

// handleDomainDecisionURI turns an in-browser authorization click into one
// DomainChoice. Duplicate events from NavigationStarting and
// LaunchingExternalUriScheme are ignored.
func (p *Page) handleDomainDecisionURI(uri string) {
	if p == nil || p.pendingURL == "" || p.domainChoiceSent {
		return
	}
	decision := strings.TrimPrefix(uri, domainDecisionPrefix)
	if decision != "allow-once" && decision != "allow-always" && decision != "deny" {
		return
	}
	p.domainChoiceSent = true
	if p.host != nil && p.host.onDomainChoice != nil {
		p.host.onDomainChoice(DomainChoice{
			TunnelID: p.tunnelID, SiteName: p.siteName,
			Host: p.pendingHost, URL: p.pendingURL, Decision: decision,
		})
	}
}

// ResolveDomainPrompt routes a management decision to the page that raised it.
func (h *Host) ResolveDomainPrompt(tunnelID, siteName, url string, allow, permanent bool) error {
	for _, page := range h.pages {
		if page.tunnelID == tunnelID && page.siteName == siteName && page.pendingURL == url {
			return page.ResolveDomainPrompt(url, allow, permanent)
		}
	}
	return fmt.Errorf("no pending domain prompt for %s", url)
}

type Host struct {
	mullvadExecutable  string
	mullvadDataDir     string
	mullvadProxyAddr   string
	mullvadRejectProxy *browserproxy.Proxy
	mullvadSessions    map[string]*mullvad.Session
	mullvadPages       map[string]*Page
	env                *com.ICoreWebView2Environment
	env10              *com.ICoreWebView2Environment10
	pages              []*Page
	tunnelWindows      map[string]*TunnelWindow
	visible            bool
	onSiteClosed       func(string)
	onAddSite          func(browserID, address, title string)
	onTunnelState      func(TunnelState)
	onDomainPrompt     func(DomainPrompt)
	onDomainChoice     func(DomainChoice)
	onSessionChoice    func(SessionChoice)
	onCredentialSave   func(CredentialSave)
	blockedMu          sync.Mutex
	blocked            int64
	lastBlock          string
	lastReason         string
	trackingLevel      atomic.Int32
}

func (h *Host) TrackingLevel() int32 {
	if h == nil || h.mullvadExecutable != "" {
		return 0
	}
	return h.trackingLevel.Load()
}

func (h *Host) applyTrackingPrevention(webview *com.ICoreWebView2) {
	if h == nil || webview == nil {
		return
	}
	webview13 := webview.GetICoreWebView2_13()
	if webview13 == nil {
		return
	}
	defer webview13.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview13)))
	profile, err := webview13.GetProfile()
	if err != nil || profile == nil {
		return
	}
	defer profile.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile)))
	profile3 := profile.GetICoreWebView2Profile3()
	if profile3 == nil {
		return
	}
	defer profile3.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile3)))
	if err := profile3.PutPreferredTrackingPreventionLevel(com.COREWEBVIEW2_TRACKING_PREVENTION_LEVEL_STRICT); err != nil {
		return
	}
	if level, err := profile3.GetPreferredTrackingPreventionLevel(); err == nil {
		h.trackingLevel.Store(int32(level))
	}
}

func (h *Host) applyPasswordAutosave(webview *com.ICoreWebView2, persistent bool) {
	if h == nil || webview == nil || !persistent {
		return
	}
	webview13 := webview.GetICoreWebView2_13()
	if webview13 == nil {
		return
	}
	defer webview13.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview13)))
	profile, err := webview13.GetProfile()
	if err != nil || profile == nil {
		return
	}
	defer profile.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile)))
	profile6 := profile.GetICoreWebView2Profile6()
	if profile6 == nil {
		return
	}
	defer profile6.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile6)))
	_ = profile6.PutIsPasswordAutosaveEnabled(true)
}

func (h *Host) recordBlocked(target, reason string) {
	h.blockedMu.Lock()
	h.blocked++
	h.lastBlock = target
	h.lastReason = reason
	h.blockedMu.Unlock()
	for _, window := range h.tunnelWindows {
		if window != nil {
			window.invalidate()
		}
	}
}

func (h *Host) BlockedCount() int64 {
	h.blockedMu.Lock()
	defer h.blockedMu.Unlock()
	return h.blocked
}

func (h *Host) LastBlocked() (string, string) {
	h.blockedMu.Lock()
	defer h.blockedMu.Unlock()
	return h.lastBlock, h.lastReason
}

func (h *Host) Close() {
	defer h.closeMullvad()
	for id := range h.tunnelWindows {
		if w := h.tunnelWindows[id]; w != nil {
			w.shutdown()
		}
	}
	for len(h.pages) > 0 {
		h.ReleasePage(h.pages[len(h.pages)-1])
	}
	if h.env10 != nil {
		h.env10.Vtbl.Release.Call(uintptr(unsafe.Pointer(h.env10)))
		h.env10 = nil
	}
	if h.env != nil {
		h.env.Vtbl.Release.Call(uintptr(unsafe.Pointer(h.env)))
		h.env = nil
	}
}

func startHost(ctx context.Context, userDataDir, additionalArgs string, visible bool) (*Host, error) {
	if err := coInitialize(); err != nil {
		return nil, fmt.Errorf("CoInitializeEx: %w", err)
	}

	h := &Host{visible: visible, tunnelWindows: make(map[string]*TunnelWindow)}
	ch := make(chan *com.ICoreWebView2Environment, 1)
	handler := &envHandler{ch: ch}
	var err error
	if additionalArgs == "" {
		err = webviewloader.CreateCoreWebView2EnvironmentWithOptions(handler, webviewloader.WithUserDataFolder(userDataDir))
	} else {
		err = webviewloader.CreateCoreWebView2EnvironmentWithOptions(
			handler,
			webviewloader.WithUserDataFolder(userDataDir),
			webviewloader.WithAdditionalBrowserArguments(additionalArgs),
		)
	}
	if err != nil {
		return nil, fmt.Errorf("CreateCoreWebView2EnvironmentWithOptions: %w", err)
	}

	var env *com.ICoreWebView2Environment
	if err := pumpUntil(func() bool {
		select {
		case env = <-ch:
			return true
		default:
			return false
		}
	}, 30*time.Second); err != nil {
		return nil, fmt.Errorf("creating environment: %w", err)
	}
	if env == nil {
		return nil, fmt.Errorf("environment callback returned nil")
	}
	h.env = env

	var env10 *com.ICoreWebView2Environment10
	iid := com.NewGUID(env10IID)
	hr, _, _ := env.Vtbl.QueryInterface.Call(
		uintptr(unsafe.Pointer(env)),
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&env10)),
	)
	if windows.Handle(hr) != windows.S_OK || env10 == nil {
		return nil, fmt.Errorf("QueryInterface ICoreWebView2Environment10: hr=0x%08x", uint32(hr))
	}
	h.env10 = env10

	select {
	case <-ctx.Done():
		h.Close()
		return nil, ctx.Err()
	default:
	}
	return h, nil
}

func safeProfileName(site string) string {
	sum := sha1.Sum([]byte(site))
	return "site-" + hex.EncodeToString(sum[:8])
}

// PageOptions describes one browser tab/page. KeepLogin selects the persistent
// tunnel profile; false creates an InPrivate, per-site profile that is discarded
// when its controllers close. Permissions is the per-site allowlist; everything
// else stays denied. AllowWebRTC must be chosen before the document is created.
type PageOptions struct {
	TimeZone         string // Captured when the browser window opens.
	SiteName         string
	SiteID           string
	PermissionOrigin string // Preset origin, independent of the last visited address.
	Identity         string
	URL              string
	AllowHosts       []string
	KeepLogin        bool
	Permissions      []string
	AllowWebRTC      bool
	// PolicyURL overrides the URL used to seed the navigation policy. It is
	// used for popup tabs: navigate to an unknown target while the policy is
	// still based on the opener page, so the normal prompt flow runs.
	PolicyURL string
	// SkipInitialNavigate creates the page without navigating to URL, for
	// callers that immediately supply their own content (blank tabs).
	SkipInitialNavigate bool
	// LocalOrigins are the tunnel's local forward origins. They are always
	// allowed, in addition to the tab's own origin and host whitelist.
	LocalOrigins []string
	// Home is the tunnel start page content.
	Home browserprotocol.HomeData
	// Theme is system | light | dark.
	Theme string
	// AllowExternal is true only for hosts with a per-tunnel proxy. Shared
	// local-only hosts must block external navigation instead of prompting,
	// because they have no proxy and must never go direct.
	AllowExternal bool
	// DisableDomainWhitelist turns off domain checks for this page's external
	// traffic. It takes effect only together with AllowExternal, so a local-only
	// page stays fail-closed even if the flag is set.
	DisableDomainWhitelist bool
	// Window is the saved normal rectangle for the tunnel browser window.
	Window *browserprotocol.WindowPlacement
}

// profileKey returns the WebView2 profile directory key. A tunnel identity
// wins over the site name so every site opened through one SSH tunnel shares
// the same login/cookie jar; different tunnels stay isolated.
func profileKey(site, identity string) string {
	if identity == "" {
		return safeProfileName(site)
	}
	return browseridentity.ProfileDirName(identity)
}

// profileKeyFor keeps the persistent tunnel profile for keepLogin, and uses a
// per-site InPrivate profile otherwise so ephemeral sites do not share cookies.
func profileKeyFor(site, identity string, keepLogin bool) string {
	if keepLogin {
		return profileKey(site, identity)
	}
	sum := sha1.Sum([]byte("ephemeral:" + identity + "\x00" + site))
	return "ephemeral-" + hex.EncodeToString(sum[:8])
}

func (h *Host) Open(profile, url string) (*Page, error) {
	return h.OpenIdentity(profile, "", url)
}

// OpenIdentity opens a visible browser window for siteName using the profile
// identified by identity (typically a tunnel ID). An empty identity keeps the
// legacy per-site profile behavior.
func (h *Host) OpenIdentity(siteName, identity, url string) (*Page, error) {
	return h.OpenIdentityWithHosts(siteName, identity, url, nil)
}

// OpenIdentityWithHosts is OpenIdentity with an explicit per-page host
// whitelist. The whitelist permits top-level navigation and subresources to
// the listed hosts (and their subdomains); all other HTTP(S) destinations stay
// blocked.
func (h *Host) OpenIdentityWithHosts(siteName, identity, url string, allowHosts []string) (*Page, error) {
	return h.OpenWithOptions(PageOptions{
		SiteName: siteName, Identity: identity, URL: url, AllowHosts: allowHosts,
		KeepLogin: true, AllowExternal: true,
	})
}

func (h *Host) OpenWithOptions(opts PageOptions) (*Page, error) {
	return h.openPage(opts, h.visible, nil)
}

func (h *Host) openPage(opts PageOptions, visible bool, parent *nativeWindow) (*Page, error) {
	url, allowHosts := opts.URL, opts.AllowHosts
	policyURL := url
	if opts.PolicyURL != "" {
		policyURL = opts.PolicyURL
	}
	policy, err := NewNavigationPolicyWithHosts(policyURL, allowHosts)
	if err != nil {
		return nil, err
	}
	policy.SetLocalOrigins(opts.LocalOrigins)
	policy.SetAllowAll(opts.DisableDomainWhitelist && opts.AllowExternal)
	origin := opts.PermissionOrigin
	if origin == "" {
		origin = policy.Origin()
	}
	pageKey := browserprotocol.PageKey(opts.SiteName, opts.Identity)
	page := &Page{
		host: h, env: h.env, profile: pageKey, siteName: opts.SiteName, siteID: opts.SiteID, permissionOrigin: origin, tunnelID: opts.Identity,
		URL: url, lastNavigationURL: url, lastGet: true, policy: policy,
		keepLogin: opts.KeepLogin, allowWebRTC: opts.AllowWebRTC, allowExternal: opts.AllowExternal,
		allowHosts: append([]string(nil), allowHosts...), permissions: append([]string(nil), opts.Permissions...),
		localOrigins: append([]string(nil), opts.LocalOrigins...), allowedPermissions: permissionSet(opts.Permissions),
		useMullvad: h.mullvadExecutable != "" && opts.SiteName != "__home__",
	}
	page.onClosed = func() {
		if h.onSiteClosed != nil {
			h.onSiteClosed(pageKey)
		}
	}
	if parent != nil && page.useMullvad {
		// Normal Gecko tabs need a WebView2 controller only for an internal prompt.
		page.window = parent
	} else {
		window, err := createWindow("山水·子房 · "+opts.SiteName, visible)
		if err != nil {
			return nil, err
		}
		page.window, page.ownsWindow = window, true
		window.onClose = func() { page.markClosed(); window.destroy() }
		if err := h.initWebView(page); err != nil {
			window.destroy()
			return nil, err
		}
	}
	if !opts.SkipInitialNavigate {
		if err := page.Navigate(url); err != nil {
			h.ReleasePage(page)
			return nil, fmt.Errorf("Navigate: %w", err)
		}
	}
	h.pages = append(h.pages, page)
	return page, nil
}

func (h *Host) initWebView(page *Page) (err error) {
	window := page.window
	defer func() {
		if err != nil {
			page.releaseWebView()
		}
	}()
	options, err := h.env10.CreateCoreWebView2ControllerOptions()
	if err != nil {
		return fmt.Errorf("CreateCoreWebView2ControllerOptions: %w", err)
	}
	defer options.Vtbl.Release.Call(uintptr(unsafe.Pointer(options)))

	profileKey := profileKeyFor(page.siteName, page.tunnelID, page.keepLogin)
	if err := options.PutProfileName(profileKey); err != nil {
		return fmt.Errorf("profile %q: %w", profileKey, err)
	}
	if !page.keepLogin {
		if err := options.PutIsInPrivateModeEnabled(true); err != nil {
			return fmt.Errorf("profile %q inprivate: %w", profileKey, err)
		}
	}

	callback := newControllerHandler()
	defer callback.Release()
	if err := h.env10.CreateCoreWebView2ControllerWithOptions(
		com.HWND(window.hwnd),
		options,
		callback.handler,
	); err != nil {
		return fmt.Errorf("CreateCoreWebView2ControllerWithOptions: %w", err)
	}
	if err := pumpUntil(func() bool { return callback.completed }, 30*time.Second); err != nil {
		callback.abandoned = true
		return fmt.Errorf("creating controller: %w", err)
	}
	created := callback.result
	if created.controller == nil {
		return fmt.Errorf("controller callback returned nil (hr=0x%08x)", uint32(created.hr))
	}
	controller := created.controller
	page.controller = controller
	if page.closed.Load() {
		return fmt.Errorf("page is closed")
	}
	if err := controller.PutIsVisible(page.ownsWindow); err != nil {
		return fmt.Errorf("PutIsVisible: %w", err)
	}
	if page.ownsWindow {
		width, height := window.clientSize()
		if err := controller.PutBounds(com.RECT{Right: width, Bottom: height}); err != nil {
			return fmt.Errorf("PutBounds: %w", err)
		}
	}

	webview, err := controller.GetCoreWebView2()
	if err != nil {
		return fmt.Errorf("GetCoreWebView2: %w", err)
	}
	page.webview = webview
	h.applyTrackingPrevention(webview)
	h.applyPasswordAutosave(webview, page.keepLogin)
	navHandler := com.NewICoreWebView2NavigationStartingEventHandler(&navigationHandler{page: page})
	if _, err := webview.AddNavigationStarting(navHandler); err != nil {
		return fmt.Errorf("AddNavigationStarting: %w", err)
	}
	page.navHandler = navHandler
	navDone := com.NewICoreWebView2NavigationCompletedEventHandler(&navigationCompletedHandler{page: page})
	if _, err := webview.AddNavigationCompleted(navDone); err != nil {
		return fmt.Errorf("AddNavigationCompleted: %w", err)
	}
	page.navDoneHandler = navDone

	if titleHandler := com.NewICoreWebView2DocumentTitleChangedEventHandler(&documentTitleHandler{page: page}); titleHandler != nil {
		if _, err := webview.AddDocumentTitleChanged(titleHandler); err == nil {
			page.titleHandler = titleHandler
		}
	}
	if sourceHandler := com.NewICoreWebView2SourceChangedEventHandler(&sourceChangedHandler{page: page}); sourceHandler != nil {
		if _, err := webview.AddSourceChanged(sourceHandler); err == nil {
			page.sourceHandler = sourceHandler
		}
	}

	for _, pattern := range []string{"http://*/*", "https://*/*", "ws://*/*", "wss://*/*"} {
		if err := webview.AddWebResourceRequestedFilter(pattern, com.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_ALL); err != nil {
			return fmt.Errorf("AddWebResourceRequestedFilter(%s): %w", pattern, err)
		}
	}
	resourceHandler := com.NewICoreWebView2WebResourceRequestedEventHandler(&webResourceHandler{page: page})
	if _, err := webview.AddWebResourceRequested(resourceHandler); err != nil {
		return fmt.Errorf("AddWebResourceRequested: %w", err)
	}
	page.resourceHandler = resourceHandler

	newWindow := com.NewICoreWebView2NewWindowRequestedEventHandler(&newWindowHandler{page: page})
	if _, err := webview.AddNewWindowRequested(newWindow); err != nil {
		return fmt.Errorf("AddNewWindowRequested: %w", err)
	}
	page.newWindowHandler = newWindow

	permission := com.NewICoreWebView2PermissionRequestedEventHandler(&permissionHandler{page: page})
	if _, err := webview.AddPermissionRequested(permission); err != nil {
		return fmt.Errorf("AddPermissionRequested: %w", err)
	}
	page.permissionHandler = permission

	dialogs := com.NewICoreWebView2ScriptDialogOpeningEventHandler(&scriptDialogHandler{page: page})
	if _, err := webview.AddScriptDialogOpening(dialogs); err != nil {
		return fmt.Errorf("AddScriptDialogOpening: %w", err)
	}
	page.dialogHandler = dialogs

	if webview4 := webview.GetICoreWebView2_4(); webview4 != nil {
		downloads := com.NewICoreWebView2DownloadStartingEventHandler(&downloadHandler{page: page})
		if _, err := webview4.AddDownloadStarting(downloads); err == nil {
			page.downloadHandler = downloads
			page.webview4 = webview4
		} else {
			webview4.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview4)))
		}
	}

	if webview10 := webview.GetICoreWebView2_10(); webview10 != nil {
		auth := com.NewICoreWebView2BasicAuthenticationRequestedEventHandler(&basicAuthHandler{page: page})
		if _, err := webview10.AddBasicAuthenticationRequested(auth); err == nil {
			page.basicAuthHandler = auth
			page.webview10 = webview10
		} else {
			webview10.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview10)))
		}
	}

	if webview14 := webview.GetICoreWebView2_14(); webview14 != nil {
		certificate := com.NewICoreWebView2ServerCertificateErrorDetectedEventHandler(&certificateErrorHandler{page: page})
		if _, err := webview14.AddServerCertificateErrorDetected(certificate); err == nil {
			page.certificateHandler = certificate
			page.webview14 = webview14
		} else {
			webview14.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview14)))
		}
	}

	// Observe-only: remember right-click targets and the page Save As UI so
	// that the matching user-initiated download is allowed. Neither handler
	// changes the menu or the native dialog.
	if webview11 := webview.GetICoreWebView2_11(); webview11 != nil {
		menu := com.NewICoreWebView2ContextMenuRequestedEventHandler(&contextMenuHandler{page: page})
		if _, err := webview11.AddContextMenuRequested(menu); err == nil {
			page.contextMenuHandler = menu
			page.webview11 = webview11
		} else {
			webview11.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview11)))
		}
	}
	if webview25 := webview.GetICoreWebView2_25(); webview25 != nil {
		saveAs := com.NewICoreWebView2SaveAsUIShowingEventHandler(&saveAsUIHandler{page: page})
		if _, err := webview25.AddSaveAsUIShowing(saveAs); err == nil {
			page.saveAsHandler = saveAs
			page.webview25 = webview25
		} else {
			webview25.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview25)))
		}
	}

	if webview15 := webview.GetICoreWebView2_15(); webview15 != nil {
		favicon := com.NewICoreWebView2FaviconChangedEventHandler(&faviconChangedHandler{page: page})
		if _, err := webview15.AddFaviconChanged(favicon); err == nil {
			page.faviconHandler = favicon
			page.webview15 = webview15
		} else {
			webview15.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview15)))
		}
	}

	injection := &scriptInjectionHandler{}
	injectionHandler := com.NewICoreWebView2AddScriptToExecuteOnDocumentCreatedCompletedHandler(injection)
	internalHome := page.siteName == "__home__"
	guards := filePickerGuardScript
	if internalHome {
		guards += homeLinkScript
	}
	if !internalHome && !page.useMullvad {
		guards += fingerprintGuardScript(fingerprintSeed(page.tunnelID, page.siteName))
		if !page.allowWebRTC {
			guards += privacyGuardScript
		}
	}
	if err := webview.AddScriptToExecuteOnDocumentCreated(guards, injectionHandler); err == nil {
		page.injectionHandler = injectionHandler
	}

	msgHandler := com.NewICoreWebView2WebMessageReceivedEventHandler(&webMessageHandler{page: page})
	if _, err := webview.AddWebMessageReceived(msgHandler); err == nil {
		page.webMessageHandler = msgHandler
	}

	if webview18 := webview.GetICoreWebView2_18(); webview18 != nil {
		handler := com.NewICoreWebView2LaunchingExternalUriSchemeEventHandler(&externalSchemeHandler{page: page})
		if _, err := webview18.AddLaunchingExternalUriScheme(handler); err == nil {
			page.webview18 = webview18
			page.externalScheme = handler
		} else {
			webview18.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview18)))
		}
	}

	// Fail closed even if the ScriptDialogOpening event is not raised for an
	// offscreen/background window: disable Chromium's default JS dialogs too.
	if settings, err := webview.GetSettings(); err == nil {
		_ = settings.PutAreDefaultScriptDialogsEnabled(false)
		settings.Vtbl.Release.Call(uintptr(unsafe.Pointer(settings)))
	}

	return nil
}

// OpenIdentityHidden creates a controller in an off-screen window. The caller
// can reparent it into a shared tunnel window, which is how tabs are created
// without flashing a temporary top-level window.
func (h *Host) OpenIdentityHidden(siteName, identity, url string) (*Page, error) {
	return h.OpenIdentityHiddenWithHosts(siteName, identity, url, nil)
}

func (h *Host) OpenIdentityHiddenWithHosts(siteName, identity, url string, allowHosts []string) (*Page, error) {
	return h.OpenHiddenWithOptions(PageOptions{
		SiteName: siteName, Identity: identity, URL: url, AllowHosts: allowHosts,
		KeepLogin: true, AllowExternal: true,
	})
}

func (h *Host) OpenHiddenWithOptions(opts PageOptions) (*Page, error) {
	return h.openPage(opts, false, nil)
}

// ReparentPage moves an existing controller into a shared tunnel window and
// destroys its temporary hidden window.
func (h *Host) ReparentPage(page *Page, parent *nativeWindow) error {
	if page == nil || page.controller == nil || parent == nil {
		return fmt.Errorf("page or parent is nil")
	}
	_ = page.SetVisible(false)
	if err := page.controller.PutParentWindow(com.HWND(parent.hwnd)); err != nil {
		return fmt.Errorf("PutParentWindow(%x -> %x): %w", page.window.hwnd, parent.hwnd, err)
	}
	old := page.window
	page.window = parent
	page.ownsWindow = false
	if old != nil {
		old.onClose = nil
		old.destroy()
	}
	return nil
}

func (h *Host) ReleasePage(page *Page) {
	if page == nil {
		return
	}
	page.closed.Store(true)
	if page.launch != nil {
		page.launch.cancel()
	}
	page.closeMullvadPage()
	for i, existing := range h.pages {
		if existing == page {
			h.pages = append(h.pages[:i], h.pages[i+1:]...)
			break
		}
	}
	page.releaseWebView()
	if page.window != nil && page.ownsWindow {
		page.window.destroy()
		page.window = nil
	}
}

func (page *Page) releaseWebView() {
	if page.shortcutHandler != nil {
		_ = page.controller.RemoveAcceleratorKeyPressed(page.shortcutToken)
		page.shortcutHandler = nil
	}
	if page.webview18 != nil {
		page.webview18.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview18)))
		page.webview18 = nil
	}
	page.releaseSaveHooks()
	if page.webview15 != nil {
		page.webview15.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview15)))
		page.webview15 = nil
	}
	if page.webview14 != nil {
		page.webview14.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview14)))
		page.webview14 = nil
	}
	if page.webview10 != nil {
		page.webview10.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview10)))
		page.webview10 = nil
	}
	if page.webview4 != nil {
		page.webview4.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview4)))
		page.webview4 = nil
	}
	if page.webview != nil {
		page.webview.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview)))
		page.webview = nil
	}
	if page.controller != nil {
		page.controller.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.controller)))
		page.controller = nil
	}
}

func (h *Host) Navigate(page *Page, url string) error {
	return page.Navigate(url)
}
