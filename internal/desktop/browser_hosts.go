package desktop

import (
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

// Each slot belongs to a browser ID even when two browsers use the same route.
type browserHostSlot struct {
	commandMu       sync.Mutex
	key             string
	browserID       string
	shared          bool
	host            *browserclient.Host
	dataDir         string
	proxyAddr       string
	restartTimer    *time.Timer
	stableTimer     *time.Timer
	idleTimer       *time.Timer
	restartAttempts int
	starting        bool
	startup         *browserStartup
}

type browserStartup struct {
	requests   []OpenBrowserRequest
	promptTabs []browsersession.Tab
}

func (d *desktopApp) browserSlotLocked(key string) *browserHostSlot {
	if d.browserHosts == nil {
		d.browserHosts = make(map[string]*browserHostSlot)
	}
	slot := d.browserHosts[key]
	if slot == nil {
		slot = &browserHostSlot{key: key, shared: key == ""}
		d.browserHosts[key] = slot
	}
	return slot
}

// Never wait for an instance while holding the shared registry. A global
// stop waits for in-flight operations before retiring the slots and proxies.
func (d *desktopApp) lockBrowser(key string) func() {
	return d.lockBrowserSlot(key, true)
}

// A late status event, timer or window notification cannot recreate a slot
// after stop-all. Only opening or editing an instance creates one.
func (d *desktopApp) lockExistingBrowser(key string) func() {
	return d.lockBrowserSlot(key, false)
}

func (d *desktopApp) lockBrowserSlot(key string, create bool) func() {
	d.browserLifecycle.RLock()
	d.browserMu.Lock()
	slot := d.browserHosts[key]
	if create {
		slot = d.browserSlotLocked(key)
	}
	d.browserMu.Unlock()
	if slot == nil {
		d.browserLifecycle.RUnlock()
		return nil
	}
	slot.commandMu.Lock()
	d.browserMu.Lock()
	return func() {
		d.browserMu.Unlock()
		slot.commandMu.Unlock()
		d.browserLifecycle.RUnlock()
	}
}

// The caller keeps this instance's command lock across blocking I/O. No
// shared maps may be accessed by call while other instances make progress.
func (d *desktopApp) browserIOLocked(call func() error) error {
	d.browserMu.Unlock()
	defer d.browserMu.Lock()
	return call()
}

func (d *desktopApp) browserQuitting() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.quitting
}

// The built-in local browser keeps its historical directory key on upgrade.
func (d *desktopApp) hostKeyForTunnel(tunnelID string) string {
	if tunnelID == "" || tunnelID == browseridentity.LocalID {
		return ""
	}
	return tunnelID
}

func browserHostDirKey(key string) string {
	return browseridentity.HostDirKey(key)
}

func (d *desktopApp) browserHostDataDir(key string) string {
	return filepath.Join(d.browserDataDir, "hosts", browserHostDirKey(key))
}

func (d *desktopApp) openBrowserHost(req OpenBrowserRequest) error {
	browserID := req.BrowserID
	if browserID == "" {
		browserID = req.TunnelID
	}
	req.BrowserID = browserID
	req.TunnelID = browserID
	if browserID == "" {
		return fmt.Errorf("缺少浏览器 ID")
	}
	unlock := d.lockBrowser(d.hostKeyForTunnel(browserID))
	defer unlock()
	if d.browserQuitting() {
		return fmt.Errorf("程序正在退出")
	}
	browser, ok := d.browserByID(browserID)
	if !ok {
		return fmt.Errorf("浏览器不存在")
	}
	if req.ExpectedRouteID != "" && browser.RouteID != req.ExpectedRouteID {
		return fmt.Errorf("浏览器绑定的链路已变更，请重新选择")
	}
	if req.SiteID != "" && d.siteForRequest(req) == nil {
		return fmt.Errorf("站点已修改或移除，请重新选择")
	}
	if parsed, err := url.Parse(req.URL); req.URL != "" && err == nil &&
		(browser.RouteID == "" || browser.ID == browseridentity.LocalID) &&
		!browserpolicy.IsLoopback(parsed.Hostname()) {
		return fmt.Errorf("该浏览器未绑定链路，不能访问外部地址")
	}
	slot := d.browserSlotLocked(d.hostKeyForTunnel(browserID))
	slot.browserID = browserID
	d.cancelBrowserTimersLocked(slot)
	slot.restartAttempts = 0
	if req.URL == "" {
		return d.openBrowserLocked(slot, nil)
	}
	return d.openBrowserLocked(slot, []OpenBrowserRequest{req})
}

func (d *desktopApp) openBrowserLocked(slot *browserHostSlot, requests []OpenBrowserRequest) error {
	browserID := slot.browserID
	_, open := d.browserTunnelHost[browserID]
	open = open && slot.host != nil && slot.host.Alive()
	if !open {
		slot.starting = true
		d.emitBrowserWindowsLocked()
		defer func() {
			if slot.starting {
				slot.starting = false
				d.emitBrowserWindowsLocked()
			}
		}()
	}
	host, err := d.ensureBrowserHostLocked(browserID)
	if err != nil {
		return err
	}
	name, status := d.browserDisplay(browserID)
	showWindow := !open || len(requests) == 0
	if showWindow {
		options := d.browserTabOptions(browserID)
		if !open && len(requests) > 0 {
			options.StartupSite = requests[0].SiteName
			options.KeepLogin = d.siteBrowserOptions(requests[0], !slot.shared).KeepLogin
		}
		if err := d.browserIOLocked(func() error {
			return host.OpenTunnelWithOptions(browserID, name, status, options)
		}); err != nil {
			d.scheduleIdleCloseLocked(slot)
			return fmt.Errorf("打开浏览器失败：%w", err)
		}
	}
	if !open {
		if d.browserTunnelHost == nil {
			d.browserTunnelHost = make(map[string]string)
		}
		d.browserTunnelHost[browserID] = slot.key
		slot.startup = &browserStartup{}
		slot.starting = false
		d.emitBrowserWindowsLocked()
	}
	if slot.startup != nil {
		slot.startup.requests = append(slot.startup.requests, requests...)
		// The route may have finished connecting while Gecko opened the window.
		_, current := d.browserDisplay(browserID)
		if current != status || !showWindow {
			if err := d.browserIOLocked(func() error {
				return host.UpdateTunnelStatus(browserID, current)
			}); err != nil {
				return err
			}
		}
		return d.advanceBrowserStartupLocked(slot, current)
	}
	return d.openBrowserRequestsLocked(slot, requests)
}

func (d *desktopApp) openBrowserRequestsLocked(slot *browserHostSlot, requests []OpenBrowserRequest) error {
	var firstErr error
	for _, req := range requests {
		if err := d.openBrowserRequestLocked(slot, req); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (d *desktopApp) refreshForwardBrowserPolicies() {
	d.browserMu.Lock()
	ids := make([]string, 0, len(d.browserTunnelHost))
	for id := range d.browserTunnelHost {
		ids = append(ids, id)
	}
	d.browserMu.Unlock()
	for _, id := range ids {
		d.updateTunnelTabPolicy(id)
	}
}

// updateTunnelTabPolicy applies the browser whitelist and start page content
// to every open tab of that browser.
func (d *desktopApp) updateTunnelTabPolicy(tunnelID string) {
	if tunnelID == "" {
		return
	}
	go func() {
		unlock := d.lockExistingBrowser(d.hostKeyForTunnel(tunnelID))
		if unlock == nil {
			return
		}
		defer unlock()
		key, open := d.browserTunnelHost[tunnelID]
		slot := d.browserHosts[key]
		if !open || slot == nil || slot.host == nil || !slot.host.Alive() {
			return
		}
		options := d.browserTabOptions(tunnelID)
		if err := d.browserIOLocked(func() error {
			return slot.host.UpdateTunnelPolicy(tunnelID, options.AllowHosts, options.LocalOrigins, options.Home, options.DisableDomainWhitelist)
		}); err != nil {
			log.Printf("browser policy update failed (%s): %v", tunnelID, err)
		}
	}()
}

func (d *desktopApp) browserTabOptions(browserID string) browserclient.TabOptions {
	browser, _ := d.browserByID(browserID)
	allowExternal := browser.RouteID != "" && browser.ID != browseridentity.LocalID
	forwardOrigins := d.browserForwardOrigins(browserID)
	return browserclient.TabOptions{
		TimeZone:               browser.TimeZone,
		KeepLogin:              true,
		AllowExternal:          allowExternal,
		DisableDomainWhitelist: browser.DomainWhitelistOff(),
		AllowHosts:             d.browserAllowedHosts(browserID),
		LocalOrigins:           d.browserLocalOrigins(browserID, forwardOrigins),
		Home:                   d.homeDataForBrowser(browserID, forwardOrigins),
		Theme:                  d.settings.EffectiveTheme(),
		Window:                 d.storedTunnelWindow(browserID),
	}
}

// refreshTunnelProxyAllow updates the browser proxy's host whitelist and domain
// check switch.
func (d *desktopApp) refreshTunnelProxyAllow(browserID string) {
	if browserID == "" {
		return
	}
	if rt := d.browserRuntimeByID(browserID); rt != nil {
		browser, _ := d.browserByID(browserID)
		rt.SetHosts(d.browserAllowedHosts(browserID))
		rt.SetAllowAll(browser.DomainWhitelistOff())
	}
}

// allowTunnelHostOnce grants one proxied connection to host.
func (d *desktopApp) allowTunnelHostOnce(browserID, host string) {
	if browserID == "" || host == "" {
		return
	}
	if rt := d.browserRuntimeByID(browserID); rt != nil {
		rt.AllowOnce(host)
	}
}

func (d *desktopApp) ensureBrowserHostLocked(browserID string) (*browserclient.Host, error) {
	hostKey := d.hostKeyForTunnel(browserID)
	slot := d.browserSlotLocked(hostKey)
	slot.browserID = browserID
	browser, ok := d.browserByID(browserID)
	if !ok {
		return nil, fmt.Errorf("浏览器不存在")
	}
	d.cancelIdleTimerLocked(slot)
	if slot.host != nil && !slot.host.Alive() {
		log.Printf("browserhost exited before open: %v", slot.host.ExitError())
		slot.host = nil
		delete(d.browserTunnelHost, browserID)
		slot.startup = nil
		d.stopBrowserRuntimeLocked(browserID)
	}
	if slot.host != nil {
		return slot.host, nil
	}

	exe, err := os.Executable()
	if err != nil {
		return nil, fmt.Errorf("无法定位山水·子房可执行文件：%w", err)
	}
	identity := browseridentity.For(browserID, browser.RouteID)
	dataDir := d.browserHostDataDir(identity.HostKey)
	var browserExe string
	err = d.browserIOLocked(func() error {
		if err := os.MkdirAll(dataDir, 0o755); err != nil {
			return fmt.Errorf("创建浏览器数据目录失败：%w", err)
		}
		if err := mullvad.ResolveProfileRemoval(dataDir, browserID, false); err != nil {
			return fmt.Errorf("浏览器资料恢复失败：%w", err)
		}
		var prepareErr error
		browserExe, prepareErr = ensureBrowserExecutable(exe)
		return prepareErr
	})
	if err != nil {
		return nil, err
	}
	proxyAddr := "127.0.0.1:1"
	failClosed := true
	if rt, err := d.ensureBrowserRuntimeLocked(browser); err != nil {
		log.Printf("browser route unavailable (%s): %v", browserID, err)
		d.emitBrowserError("链路不可用：" + err.Error())
	} else {
		rt.SetHosts(d.browserAllowedHosts(browserID))
		rt.SetAllowAll(browser.DomainWhitelistOff())
		proxyAddr = rt.ProxyAddr()
		failClosed = rt.LocalOnly()
	}
	options := browserclient.Options{
		InstanceID: browserID,
		UserData:   dataDir,
		RuntimeDir: mullvadruntime.Directory(filepath.Dir(exe)),
		Visible:    d.browserVisible,
		ProxyAddr:  proxyAddr,
		FailClosed: failClosed,
		TaskbarID:  identity.TaskbarID,
		OnLog: func(line string) {
			if message := browserDiagnostic(line); message != "" {
				log.Printf("browserhost[%s]: %s", hostKey, message)
			}
		},
	}
	var host *browserclient.Host
	err = d.browserIOLocked(func() error {
		var startErr error
		host, startErr = browserclient.StartWithOptions(browserExe, options)
		return startErr
	})
	if err != nil {
		d.stopBrowserRuntimeLocked(browserID)
		return nil, fmt.Errorf("浏览器宿主启动失败：%w", err)
	}
	slot.host = host
	slot.dataDir = dataDir
	slot.proxyAddr = proxyAddr
	log.Printf("browserhost started host=%q browser=%q pid=%d proxy=%q failClosed=%t dir=%s", hostKey, browserID, host.PID(), proxyAddr, failClosed, dataDir)
	if hostKey != "" {
		d.emitBrowserEvent(browserID, "info", "浏览器宿主已启动")
	}
	if d.app != nil {
		d.app.Event.Emit("browser:hosts-changed", map[string]string{"tunnelId": browserID})
	}
	go func() {
		d.watchBrowserStates(host)
		d.watchBrowserHost(slot, host)
	}()
	go d.watchBrowserSites(browserID, host)
	go d.watchBrowserPrompts(host)
	go d.watchBrowserChoices(host)
	go d.watchBrowserSessionChoices(host)
	go d.watchBrowserAddSiteRequests(host)
	return host, nil
}

func (d *desktopApp) storedTunnelWindow(tunnelID string) *browserprotocol.WindowPlacement {
	if d.store == nil || tunnelID == "" {
		return nil
	}
	placement, ok := d.store.BrowserWindowPlacement(tunnelID)
	if !ok {
		return nil
	}
	return &browserprotocol.WindowPlacement{
		X: placement.X, Y: placement.Y, Width: placement.Width, Height: placement.Height,
		Maximized: placement.Maximized,
	}
}

func (d *desktopApp) siteForRequest(req OpenBrowserRequest) *profile.Site {
	if d.store == nil {
		return nil
	}
	browserID := req.BrowserID
	if browserID == "" {
		browserID = req.TunnelID
	}
	for _, site := range d.store.Sites() {
		if profile.SiteBrowserID(site) != browserID {
			continue
		}
		if (req.SiteID != "" && site.ID == req.SiteID && site.URL == req.URL) ||
			(req.SiteID == "" && site.Name == req.SiteName && (req.URL == "" || req.URL == site.URL)) {
			copy := site
			return &copy
		}
	}
	return nil
}

func (d *desktopApp) browserSiteSettings(site profile.Site) browserprotocol.SiteSettings {
	return browserprotocol.SiteSettings{ID: site.ID, KeepLogin: d.siteKeepLogin(site), Permissions: append([]string(nil), site.AllowedPermissions...), AllowWebRTC: site.AllowWebRTC}
}

func (d *desktopApp) siteBrowserOptions(req OpenBrowserRequest, allowExternal bool) browserclient.TabOptions {
	browserID := req.BrowserID
	if browserID == "" {
		browserID = req.TunnelID
	}
	opts := d.browserTabOptions(browserID)
	// A caller may request external access, but a local-only browser still
	// must not receive it.
	opts.AllowExternal = allowExternal && opts.AllowExternal
	if site := d.siteForRequest(req); site != nil {
		settings := d.browserSiteSettings(*site)
		opts.SiteID, opts.PermissionOrigin = settings.ID, presetOrigin(site.URL)
		opts.KeepLogin, opts.Permissions, opts.AllowWebRTC = settings.KeepLogin, settings.Permissions, settings.AllowWebRTC
	}
	return opts
}

func (d *desktopApp) openBrowserRequestLocked(slot *browserHostSlot, req OpenBrowserRequest) error {
	name, status := d.browserDisplay(slot.browserID)
	options := d.siteBrowserOptions(req, !slot.shared)
	// A saved site may have changed while the browser was starting or
	// waiting for a restore decision. Do not open its stale URL as a new tab.
	if req.SiteID != "" && options.SiteID != req.SiteID {
		return fmt.Errorf("站点已修改或移除，请重新选择")
	}
	if err := d.browserIOLocked(func() error {
		return slot.host.OpenTunnelTab(slot.browserID, name, req.SiteName, req.URL, status, options)
	}); err != nil {
		return fmt.Errorf("打开站点失败：%w", err)
	}
	// A legacy request may have resolved a preset by name and URL. Remember
	// the identity and login mode actually used by the controller.
	req.SiteID = options.SiteID
	d.rememberBrowserSiteLocked(req, options.KeepLogin)
	return nil
}

func (d *desktopApp) rememberBrowserSiteLocked(req OpenBrowserRequest, keepLogin bool) {
	// The session snapshot owns the URLs and applies the retention policy.
	// A private tab's address must never be replayed as a fresh site click.
	if d.session != nil || !keepLogin {
		req.URL = ""
	}
	key := browserprotocol.PageKey(browserprotocol.SiteKey(req.SiteID, req.SiteName), req.BrowserID)
	if d.browserSites == nil {
		d.browserSites = make(map[string]OpenBrowserRequest)
	}
	if _, exists := d.browserSites[key]; !exists {
		d.browserOrder = append(d.browserOrder, key)
	}
	d.browserSites[key] = req
}

func (d *desktopApp) watchBrowserHost(slot *browserHostSlot, host *browserclient.Host) {
	<-host.WaitExit()
	slot.commandMu.Lock()
	defer slot.commandMu.Unlock()
	d.browserMu.Lock()
	if slot.host != host {
		d.browserMu.Unlock()
		return
	}
	slot.host = nil
	slot.startup = nil
	d.stopBrowserRuntimeLocked(slot.browserID)
	for tunnelID, key := range d.browserTunnelHost {
		if key == slot.key {
			delete(d.browserTunnelHost, tunnelID)
		}
	}
	d.emitBrowserWindowsLocked()
	log.Printf("browserhost exited (host %q): %v", slot.key, host.ExitError())
	d.browserMu.Unlock()
	if !slot.shared && slot.key != "" {
		d.emitBrowserEvent(slot.key, "warn", "浏览器宿主已退出，正在尝试恢复")
	}
	if d.app != nil {
		d.app.Event.Emit("browser:hosts-changed", map[string]string{"tunnelId": slot.key})
	}
	if d.app != nil {
		d.app.Event.Emit("browser:exited", map[string]string{
			"message": "浏览器宿主已退出，正在尝试自动恢复",
		})
	}

	d.browserMu.Lock()
	d.scheduleBrowserRestartLocked(slot)
	d.browserMu.Unlock()
}

func (d *desktopApp) watchBrowserSites(browserID string, host *browserclient.Host) {
	for pageKey := range host.ClosedSites() {
		unlock := d.lockExistingBrowser(d.hostKeyForTunnel(browserID))
		if unlock == nil {
			continue
		}
		slot := d.browserHosts[d.hostKeyForTunnel(browserID)]
		if slot == nil || slot.host != host {
			unlock()
			continue
		}
		// Legacy hosts send either a scoped PageKey or just the display name.
		name := strings.TrimPrefix(pageKey, browserprotocol.PageKey("", browserID))
		removed := d.removeBrowserSitesLocked(browserID, nil, name, false)
		unlock()
		if len(removed) != 0 && d.app != nil {
			d.app.Event.Emit("browser:site-closed", map[string]string{"site": name, "pageKey": pageKey})
		}
	}
}

func (d *desktopApp) watchBrowserStates(host *browserclient.Host) {
	for state := range host.TunnelStates() {
		d.recordBrowserState(host, state)
	}
}

func (d *desktopApp) recordBrowserState(host *browserclient.Host, state browserclient.TunnelState) {
	unlock := d.lockExistingBrowser(d.hostKeyForTunnel(state.TunnelID))
	if unlock == nil {
		return
	}
	defer unlock()
	key, open := d.browserTunnelHost[state.TunnelID]
	slot := d.browserHosts[key]
	if !open || slot == nil || slot.host != host {
		return
	}
	if state.Tabs != nil {
		d.updateTunnelSession(state.TunnelID, state.Tabs)
		return
	}
	if tab := state.ClosedRestoreTab; tab != nil && d.session != nil {
		if err := d.session.RemoveTab(state.TunnelID, tab.SiteID, tab.Name, tab.URL, tab.KeepLogin); err != nil {
			log.Printf("persist closed restored tab (%s): %v", state.TunnelID, err)
		}
	}
	if state.Window != nil && state.TunnelID != "" && d.store != nil {
		placement := profile.WindowPlacement{
			X: state.Window.X, Y: state.Window.Y,
			Width: state.Window.Width, Height: state.Window.Height,
			Maximized: state.Window.Maximized,
		}
		if err := d.store.SetBrowserWindowPlacement(state.TunnelID, placement); err != nil {
			log.Printf("save browser window placement: %v", err)
		}
	}
	if !state.Closed && (!state.TabClosed || state.SiteStillOpen) {
		return
	}
	removed := d.removeBrowserSitesLocked(state.TunnelID, state.SiteID, state.TabName, state.Closed)
	if state.Closed {
		delete(d.browserTunnelHost, state.TunnelID)
		slot.startup = nil
		d.emitBrowserWindowsLocked()
		d.scheduleIdleCloseLocked(slot)
	}
	for _, site := range removed {
		log.Printf("browser tab closed: browser=%q", state.TunnelID)
		if d.app != nil {
			d.app.Event.Emit("browser:site-closed", map[string]string{"site": site})
		}
	}
}

func (d *desktopApp) removeBrowserSitesLocked(id string, siteID *string, name string, all bool) []string {
	var removed []string
	for key, req := range d.browserSites {
		if req.TunnelID != id {
			continue
		}
		matches := req.SiteName == name
		if siteID != nil {
			matches = browserprotocol.SiteKey(req.SiteID, req.SiteName) == browserprotocol.SiteKey(*siteID, name)
		}
		if all || matches {
			removed = append(removed, req.SiteName)
			delete(d.browserSites, key)
		}
	}
	filtered := d.browserOrder[:0]
	for _, key := range d.browserOrder {
		if _, ok := d.browserSites[key]; ok {
			filtered = append(filtered, key)
		}
	}
	d.browserOrder = filtered
	return removed
}

// Queued restart requests belong to the old binding. A crashed controller
// must not replay them after an edit or deletion.
func (d *desktopApp) retireBrowserBindingLocked(id string) {
	slot := d.browserHosts[d.hostKeyForTunnel(id)]
	if slot != nil {
		d.cancelBrowserTimersLocked(slot)
		slot.startup = nil
		slot.host = nil
	}
	delete(d.browserTunnelHost, id)
	d.removeBrowserSitesLocked(id, nil, "", true)
	d.stopBrowserRuntimeLocked(id)
}

func (d *desktopApp) hasSitesForHostLocked(key string) bool {
	for _, req := range d.browserSites {
		if d.hostKeyForTunnel(req.TunnelID) == key {
			return true
		}
	}
	return false
}

func (d *desktopApp) scheduleBrowserRestartLocked(slot *browserHostSlot) {
	if !d.hasSitesForHostLocked(slot.key) || d.browserQuitting() {
		return
	}
	if slot.restartAttempts >= 3 {
		if d.app != nil {
			d.app.Event.Emit("browser:error", map[string]string{
				"message": "浏览器宿主连续崩溃，已停止自动恢复；请检查系统资源后重新打开站点",
			})
		}
		return
	}
	slot.restartAttempts++
	delay := time.Duration(1<<(slot.restartAttempts-1)) * time.Second
	if slot.restartTimer != nil {
		slot.restartTimer.Stop()
	}
	key := slot.key
	slot.restartTimer = time.AfterFunc(delay, func() { d.autoRestartBrowserHost(key) })
	log.Printf("browserhost auto-restart scheduled in %s (host %q attempt %d/3)", delay, key, slot.restartAttempts)
}

// With a session store the normal startup path handles ask/always/never.
// Replaying old clicks as well would bypass a declined prompt and duplicate
// restored tabs. Without that store only auto-approved persistent sites can
// fall back to the old controller's in-memory launch list.
func (d *desktopApp) browserRestartRequestsLocked(id string) []OpenBrowserRequest {
	if d.session != nil {
		return nil
	}
	browser, ok := d.browserByID(id)
	if !ok || browser.EffectiveSessionRestoreMode() != route.SessionRestoreAlways {
		return nil
	}
	var requests []OpenBrowserRequest
	for _, key := range d.browserOrder {
		req, ok := d.browserSites[key]
		if !ok || req.BrowserID != id || req.URL == "" {
			continue
		}
		site := d.siteForRequest(req)
		if (req.SiteID != "" && site == nil) || (site != nil && !d.siteKeepLogin(*site)) {
			continue
		}
		requests = append(requests, req)
	}
	return requests
}

func (d *desktopApp) autoRestartBrowserHost(hostKey string) {
	unlock := d.lockExistingBrowser(hostKey)
	if unlock == nil {
		return
	}
	defer unlock()
	slot := d.browserHosts[hostKey]
	if slot.host != nil || d.browserQuitting() {
		return
	}
	if !d.hasSitesForHostLocked(hostKey) {
		return
	}
	requests := d.browserRestartRequestsLocked(slot.browserID)
	log.Printf("browserhost auto-restarting (host %q attempt %d/3)", hostKey, slot.restartAttempts)
	if err := d.openBrowserLocked(slot, requests); err != nil {
		d.emitBrowserError("浏览器宿主自动恢复失败：" + err.Error())
		if slot.host == nil || !slot.host.Alive() {
			d.scheduleBrowserRestartLocked(slot)
		}
		return
	}
	log.Printf("browserhost window reopened (host %q)", hostKey)
	if d.app != nil {
		d.app.Event.Emit("browser:reopened", map[string]string{
			"message": "浏览器窗口已重新打开",
		})
	}
	if slot.stableTimer != nil {
		slot.stableTimer.Stop()
	}
	slot.stableTimer = time.AfterFunc(30*time.Second, func() {
		d.browserMu.Lock()
		slot.restartAttempts = 0
		d.browserMu.Unlock()
	})
}

func (d *desktopApp) cancelBrowserTimersLocked(slot *browserHostSlot) {
	if slot == nil {
		return
	}
	if slot.restartTimer != nil {
		slot.restartTimer.Stop()
		slot.restartTimer = nil
	}
	if slot.stableTimer != nil {
		slot.stableTimer.Stop()
		slot.stableTimer = nil
	}
	d.cancelIdleTimerLocked(slot)
}

func (d *desktopApp) cancelIdleTimerLocked(slot *browserHostSlot) {
	if slot == nil || slot.idleTimer == nil {
		return
	}
	slot.idleTimer.Stop()
	slot.idleTimer = nil
}

// scheduleIdleCloseLocked closes an idle dedicated host after its tunnel
// window is gone. The shared local-only host stays alive for other tunnels.
func (d *desktopApp) scheduleIdleCloseLocked(slot *browserHostSlot) {
	if slot == nil || slot.shared || slot.host == nil {
		return
	}
	d.cancelIdleTimerLocked(slot)
	key := slot.key
	slot.idleTimer = time.AfterFunc(60*time.Second, func() { d.closeIdleBrowserHost(key) })
}

func (d *desktopApp) closeIdleBrowserHost(key string) {
	unlock := d.lockExistingBrowser(key)
	if unlock == nil {
		return
	}
	defer unlock()
	d.releaseIdleBrowserLocked(d.browserHosts[key])
}

func (d *desktopApp) releaseIdleBrowserLocked(slot *browserHostSlot) {
	if slot == nil || slot.host == nil || d.hasSitesForHostLocked(slot.key) || d.browserQuitting() {
		return
	}
	if _, open := d.browserTunnelHost[slot.browserID]; open {
		return
	}
	host := slot.host
	slot.host = nil
	d.cancelBrowserTimersLocked(slot)
	d.stopBrowserRuntimeLocked(slot.browserID)
	d.browserMu.Unlock()
	defer d.browserMu.Lock()
	log.Printf("browserhost idle close: host=%q pid=%d", slot.key, host.PID())
	host.Close()
}

func (d *desktopApp) closeAllBrowserHosts() {
	d.browserLifecycle.Lock()
	defer d.browserLifecycle.Unlock()
	d.browserMu.Lock()
	hosts := make([]*browserclient.Host, 0, len(d.browserHosts))
	for _, slot := range d.browserHosts {
		if slot.host != nil {
			hosts = append(hosts, slot.host)
			slot.host = nil
		}
		d.cancelBrowserTimersLocked(slot)
	}
	d.browserHosts = nil
	d.browserTunnelHost = nil
	d.emitBrowserWindowsLocked()
	d.browserSites = nil
	d.browserOrder = nil
	d.closeAllBrowserRuntimesLocked()
	d.browserMu.Unlock()
	for _, host := range hosts {
		host.Close()
	}
}

func (d *desktopApp) updateOpenTabPermissions(tunnelID, siteID, origin string, permissions []string, webRTC bool) (bool, error) {
	d.browserMu.Lock()
	slot := d.browserHosts[d.hostKeyForTunnel(tunnelID)]
	var host *browserclient.Host
	if slot != nil {
		host = slot.host
	}
	d.browserMu.Unlock()
	if host == nil || !host.Alive() {
		return false, nil
	}
	return host.UpdateTabPermissions(tunnelID, siteID, origin, permissions, webRTC)
}

func (d *desktopApp) applyBrowserTheme() {
	theme := d.settings.EffectiveTheme()
	d.browserMu.Lock()
	hosts := make([]*browserclient.Host, 0, len(d.browserHosts))
	for _, slot := range d.browserHosts {
		if slot.host != nil && slot.host.Alive() {
			hosts = append(hosts, slot.host)
		}
	}
	d.browserMu.Unlock()
	for _, host := range hosts {
		h := host
		go func() {
			if err := h.UpdateTheme(theme); err != nil {
				log.Printf("browser theme update failed: %v", err)
			}
		}()
	}
}

func (d *desktopApp) watchBrowserPrompts(host *browserclient.Host) {
	for prompt := range host.Prompts() {
		d.browserMu.Lock()
		current := d.isCurrentBrowserHostLocked(host, prompt.TunnelID)
		d.browserMu.Unlock()
		if !current {
			continue
		}
		log.Printf("domain prompt: browser=%q", prompt.TunnelID)
		d.emitBrowserEvent(prompt.TunnelID, "warn", "等待域名授权："+prompt.Host)
	}
}

func (d *desktopApp) watchBrowserChoices(host *browserclient.Host) {
	for choice := range host.Choices() {
		d.applyBrowserDomainChoice(host, choice)
	}
}

func (d *desktopApp) isCurrentBrowserHostLocked(host *browserclient.Host, browserID string) bool {
	key, open := d.browserTunnelHost[browserID]
	slot := d.browserHosts[key]
	return open && slot != nil && slot.browserID == browserID && slot.host == host && host != nil && host.Alive()
}

func (d *desktopApp) applyBrowserDomainChoice(host *browserclient.Host, choice browserclient.DomainChoice) {
	if choice.TunnelID == "" || choice.TabName == "" || choice.URL == "" {
		return
	}
	// The controller already verified that this click matched its live prompt.
	// Hold its slot through the grant so an exited host's queued click cannot
	// change the whitelist or one-use proxy grant of a replacement instance.
	unlock := d.lockExistingBrowser(d.hostKeyForTunnel(choice.TunnelID))
	if unlock == nil {
		return
	}
	defer unlock()
	if !d.isCurrentBrowserHostLocked(host, choice.TunnelID) {
		return
	}
	prompt := browserclient.DomainPrompt{
		TunnelID: choice.TunnelID, TabID: choice.TabID, TabName: choice.TabName, Host: choice.Host, URL: choice.URL,
	}
	decision := choice.Decision
	if decision != "allow-once" && decision != "allow-always" && decision != "deny" {
		decision = "deny"
	}
	if decision == "allow-always" && !d.persistDomainAllow(prompt) {
		// Persisting failed (store locked or site missing); do not silently
		// pretend the host became permanent.
		decision = "allow-once"
		d.emitSiteError("未能写入浏览器白名单，已改为仅本次允许")
	}
	if decision == "allow-once" {
		// The page policy alone is not enough: the per-tunnel HTTP proxy also
		// checks the whitelist. Grant it one connection before navigating.
		d.allowTunnelHostOnce(prompt.TunnelID, prompt.Host)
	}
	go func() {
		if err := host.ResolveDomainPrompt(prompt, decision); err != nil {
			d.emitBrowserError("域名确认失败：" + err.Error())
		}
	}()
}

func (d *desktopApp) persistDomainAllow(prompt browserclient.DomainPrompt) bool {
	if d.store == nil || prompt.TunnelID == "" {
		return false
	}
	hosts := append(d.store.BrowserWhitelist(prompt.TunnelID), prompt.Host)
	hosts = browserpolicy.NormalizeValues(hosts)
	if err := d.store.SetBrowserWhitelist(prompt.TunnelID, hosts); err != nil {
		log.Printf("persist browser whitelist: %v", err)
		return false
	}
	d.refreshTunnelProxyAllow(prompt.TunnelID)
	d.updateTunnelTabPolicy(prompt.TunnelID)
	d.emitSiteList()
	d.emitRuntimeLists()
	log.Printf("browser whitelist updated: browser=%q", prompt.TunnelID)
	return true
}
