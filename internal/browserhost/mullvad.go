//go:build windows

package browserhost

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

type mullvadRequest struct {
	ID     string `json:"request"`
	URL    string `json:"url"`
	Method string `json:"method"`
}

// Authorize before continuing the channel. The one pre-approved GET is tied
// to the requested document, not to all traffic from the tab or host.
func (p *Page) allowMullvadRequest(request mullvadRequest, document bool) bool {
	target := request.URL
	if !isNavigableHTTP(target) {
		return false
	}
	if !document {
		allowed, _ := p.policy.AllowsResource(target)
		return allowed
	}
	approvedURL := p.remote.approvedURL
	p.remote.approvedURL = ""
	if request.Method == "GET" && sameRequestURL(target, approvedURL) {
		target = approvedURL
		p.lastNavigationURL = target
	} else if !p.navigationAllowed(target, request.Method != "GET" && request.Method != "HEAD") {
		return false
	}
	if err := p.ensurePermissionPolicy(); err != nil {
		log.Printf("mullvad tab permissions: %v", err)
		return false
	}
	return true
}

func (p *Page) trackMullvadDocumentRequest(request mullvadRequest, navigationID string) {
	target := request.URL
	if sameRequestURL(target, p.lastNavigationURL) {
		target = p.lastNavigationURL
	}
	p.remote.navigation.track(navigationID, target, request.Method, p.routeDown())
	p.lastGet = p.remote.navigation.method == "GET"
	p.lastNavigationURL = p.remote.navigation.url
}

// Only the public SDK entry is logged. Widget URLs and their query parameters remain private.
func turnstileLoaderNotice(target string, allowed bool) string {
	path, _, _ := strings.Cut(target, "?")
	if path != "https://challenges.cloudflare.com/turnstile/v0/api.js" {
		return ""
	}
	if !allowed {
		return "浏览器访问策略已阻断 Cloudflare Turnstile 验证组件请求"
	}
	return "正在请求 Cloudflare Turnstile 验证组件"
}

func isNavigableHTTP(target string) bool {
	return strings.HasPrefix(target, "http:") || strings.HasPrefix(target, "https:")
}

type mullvadPage struct {
	session         *mullvad.Session
	context         string
	state           PageState
	applyingPolicy  bool // A diagnostic engine call can pump pending navigation.
	policyApplied   bool
	guardID         string
	fileInterceptID string
	approvedURL     string
	documentURL     string
	navigation      mullvadNavigation
}

// Internal pages and the opening indicator use the host's controls. Only a
// bound, visible web tab uses the toolbar in the privileged Gecko document.
func (w *TunnelWindow) engineNavigationPage() *Page {
	if w == nil || w.closed || w.browserOperationsPaused() {
		return nil
	}
	t := w.activeTab()
	if t == nil || t.page == nil || t.page.internalPage || t.page.isOpeningPreset() || t.page.closed.Load() || t.page.remote == nil || !t.page.remote.session.Interactive() {
		return nil
	}
	return t.page
}

func (w *TunnelWindow) navigationAppearance() mullvad.NavigationAppearance {
	c := w.statusColor(w.chromeTheme())
	return mullvad.NavigationAppearance{Dark: w.dark, Status: browserStatusChipText(w.status), Color: fmt.Sprintf("#%02x%02x%02x", byte(c), byte(c>>8), byte(c>>16))}
}

func (w *TunnelWindow) syncNavigationAppearance() {
	if p := w.engineNavigationPage(); p != nil {
		p.remote.session.SetNavigationAppearance(w.navigationAppearance())
	}
}

func (h *Host) enableMullvad(executable, dataDir string) error {
	browser, err := mullvad.Executable(filepath.Dir(executable))
	if err != nil {
		return err
	}
	proxyAddr := strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_PROXY"))
	if proxyAddr == "" || os.Getenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED") == "1" {
		// An explicit proxy rejection avoids connection delays on each filter
		// list mirror while keeping external traffic blocked.
		proxy, err := browserproxy.Start()
		if err != nil {
			return fmt.Errorf("启动浏览器本地代理失败：%w", err)
		}
		h.mullvadRejectProxy = proxy
		proxyAddr = proxy.Addr()
	}
	h.mullvadProxyAddr = proxyAddr
	h.mullvadExecutable = browser
	h.mullvadDataDir = filepath.Join(dataDir, "mullvad")
	h.mullvadSessions = map[string]*mullvad.Session{}
	h.mullvadPages = map[string]*Page{}
	return nil
}

func (p *Page) ensureMullvad() error {
	if p.remote != nil {
		return nil
	}
	w := p.host.tunnelWindows[p.tunnelID]
	if w == nil {
		return fmt.Errorf("Mullvad 页面需要浏览器窗口")
	}
	key := mullvadProfileKey(p.siteName, p.keepLogin)
	s := p.host.mullvadSessions[key]
	initial := s == nil
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if initial {
		var err error
		launch := w.takeMullvadStartup(key, p.keepLogin)
		p.launch = launch
		s, err = launch.wait(w)
		p.launch = nil
		if p.closed.Load() {
			s.Close()
			return fmt.Errorf("浏览器标签已关闭")
		}
		if err != nil {
			return err
		}
		p.host.mullvadSessions[key] = s
		s.InstallWindowHook()
		s.SetPump(func() { pumpOnce(); p.host.processMullvadRequests(s) })
		if !s.Interactive() {
			if err := s.Call(ctx, "script.addPreloadScript", map[string]any{
				"functionDeclaration": mullvadPreloadScript,
				"arguments":           []any{map[string]any{"type": "channel", "value": map[string]any{"channel": "shanshui", "ownership": "root"}}},
			}, nil); err != nil {
				s.Close()
				delete(p.host.mullvadSessions, key)
				return err
			}
		}
	}
	id := s.ActiveContext()
	if !initial {
		var created struct {
			Context string `json:"context"`
		}
		method := "browsingContext.create"
		if s.Interactive() {
			method = "tab.create"
		}
		if err := s.Call(ctx, method, map[string]any{"type": "tab", "background": true}, &created); err != nil {
			return err
		}
		id = created.Context
	}
	remote := &mullvadPage{session: s, context: id}
	p.remote = remote
	p.host.mullvadPages[id] = p
	if w.closed || p.closed.Load() {
		p.closeMullvadPage()
		return fmt.Errorf("浏览器标签已关闭")
	}
	// Size the hidden surface before the first document lays out, not only on reveal.
	_ = p.SetBounds(w.contentRect())
	if s.Interactive() {
		if err := s.Call(ctx, "tab.bind", map[string]any{"context": id, "appearance": w.navigationAppearance()}, nil); err != nil {
			p.closeMullvadPage()
			return err
		}
		return nil
	}
	if err := s.GuardRequests(ctx, id); err != nil {
		p.closeMullvadPage()
		return err
	}
	var intercepted struct {
		Intercept string `json:"intercept"`
	}
	if err := s.Call(ctx, "network.addIntercept", map[string]any{
		"phases":      []string{"beforeRequestSent"},
		"contexts":    []string{id},
		"urlPatterns": []map[string]string{{"type": "pattern", "protocol": "file"}}}, &intercepted); err != nil {
		p.closeMullvadPage()
		return err
	}
	if p.closed.Load() {
		return fmt.Errorf("浏览器标签已关闭")
	}
	remote.fileInterceptID = intercepted.Intercept
	return nil
}

func (p *Page) remoteCall(method string, params any, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	return p.remote.session.Call(ctx, method, params, result)
}

func (p *Page) navigateMullvad(target string, reload bool) error {
	wasInternal := p.internalPage
	if !p.navigationAllowed(target, false) {
		return nil
	}
	if err := p.ensureMullvad(); err != nil {
		return err
	}
	remote := p.remote
	if err := p.ensurePermissionPolicy(); err != nil {
		return err
	}
	if p.closed.Load() {
		return fmt.Errorf("浏览器标签已关闭")
	}
	p.internalPage = false
	if wasInternal {
		p.invalidateGeckoTabOrder()
	}
	remote.approvedURL = target
	p.URL = target
	remote.state.URL = target
	remote.state.Loading = true
	p.loading.Store(true)
	navigationCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := remote.session.Navigate(navigationCtx, remote.context, target, reload); err != nil {
		return err
	}
	if p.isOpeningPreset() {
		// Count only the wait for the main document, after kernel and route setup.
		p.presetDeadline = time.Now().Add(presetResponseTimeout)
	}
	if w := p.host.tunnelWindows[p.tunnelID]; w != nil {
		_ = p.SetBounds(w.contentRect())
		if tab := w.activeTab(); tab != nil && tab.page == p {
			_ = p.SetVisible(true)
			if wasInternal && w.focused && !w.addressEditing && w.activeTab() == tab && !p.closed.Load() {
				p.focusContent()
			}
		}
	}
	p.notifyState()
	return nil
}

func (p *Page) activateMullvad() error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	w := p.host.tunnelWindows[p.tunnelID]
	w.nativeSelectionEpoch++
	// The final restored tab can be selected before the restore batch ends.
	w.nativeTabOrderDirty = w.browserOperationsPaused()
	selection := w.geckoSelection(p)
	selection.FocusContent = w.host.visible && !w.addressEditing && w.presentedTab != w.activeTab()
	return p.remote.session.SelectContext(ctx, selection)
}

func (p *Page) sharesVisibleGecko(other *Page) bool {
	return p != nil && other != nil && p.remote != nil && other.remote != nil && p.remote.session == other.remote.session &&
		!p.internalPage && !other.internalPage && !p.isOpeningPreset() && !other.isOpeningPreset()
}

func (p *Page) canSelectInGecko() bool {
	return p != nil && !p.closed.Load() && p.remote != nil && !p.internalPage && p.pendingURL == "" && !p.isOpeningPreset() && isNavigableTabURL(p.remote.documentURL)
}

func (p *Page) invalidateGeckoTabOrder() {
	if p.host != nil {
		if w := p.host.tunnelWindows[p.tunnelID]; w != nil {
			w.nativeTabOrderDirty = true
		}
	}
}

func (w *TunnelWindow) geckoSelection(p *Page) mullvad.TabSelection {
	selection := mullvad.TabSelection{Context: p.remote.context, Epoch: w.nativeSelectionEpoch}
	if w.browserOperationsPaused() || w.activeTab() == nil || w.activeTab().page != p || !p.canSelectInGecko() {
		return selection
	}
	ready := func(t *browserTab) bool {
		return !t.closed && t.page.canSelectInGecko() && t.page.remote.session == p.remote.session
	}
	first, last := w.active, w.active+1
	for first > 0 && ready(w.tabs[first-1]) {
		first--
	}
	for last < len(w.tabs) && ready(w.tabs[last]) {
		last++
	}
	selection.Order = make([]string, 0, last-first)
	for _, t := range w.tabs[first:last] {
		selection.Order = append(selection.Order, t.page.remote.context)
	}
	return selection
}

// A reorder, close or internal prompt can change the eligible run without
// changing the foreground page. Refresh its order after processing events.
func (w *TunnelWindow) refreshGeckoTabOrder() {
	if !w.nativeTabOrderDirty || w.browserOperationsPaused() {
		return
	}
	tab := w.activeTab()
	if w.closed || tab == nil || !tab.page.canSelectInGecko() || !tab.page.remote.session.Interactive() {
		return
	}
	w.nativeTabOrderDirty = false
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = tab.page.remote.session.UpdateTabOrder(ctx, w.geckoSelection(tab.page))
}

// Native fast selection is tied to one foreground window, profile and host
// selection epoch. An old event cannot reactivate a tab after a host click.
func (h *Host) adoptGeckoSelection(s *mullvad.Session, event mullvad.ManagementEvent) {
	from := h.mullvadPages[event.From]
	w := h.shortcutWindow(from)
	if w == nil || from.remote.session != s || event.Epoch == 0 || event.Epoch != w.nativeSelectionEpoch {
		return
	}
	step := 1
	if browserShortcut(event.Command) == shortcutPreviousTab {
		step = -1
	} else if browserShortcut(event.Command) != shortcutNextTab {
		return
	}
	index := (w.active + step + len(w.tabs)) % len(w.tabs)
	target := w.tabs[index]
	if target.closed || !from.canSelectInGecko() || !target.page.canSelectInGecko() || target.page.remote.session != s || target.page.remote.context != event.Context || w.browserOperationsPaused() {
		// A close, reorder or policy prompt overtook native input. Return Gecko
		// to the current host context without forwarding the shortcut again.
		_ = from.SetVisible(true)
		return
	}
	// Gecko already selected the document and assigned its focus synchronously.
	// Only the host's bookkeeping and chrome need to catch up.
	if err := s.Show(event.Context, true); err != nil {
		return
	}
	w.active, w.presentedTab = index, target
	w.syncPresetTimer()
	w.ensureTabVisible(index)
	w.updateControls()
	w.updateWindowTitle()
	w.clearTooltipHover()
}

func (p *Page) mullvadHistory(delta int) error {
	if p.internalPage {
		if delta < 0 && p.pendingURL == "" && p.remote.documentURL != "" {
			return p.returnToMullvadDocument()
		}
		return nil
	}
	method := "browsingContext.traverseHistory"
	if p.remote.session.Interactive() {
		method = "tab.history"
	}
	if err := p.remoteCall(method, map[string]any{"context": p.remote.context, "delta": delta}, nil); err != nil {
		return err
	}
	if w := p.host.tunnelWindows[p.tunnelID]; w != nil && w.activeTab() != nil && w.activeTab().page == p {
		return p.SetVisible(true)
	}
	return nil
}

func (p *Page) returnToMullvadDocument() error {
	remote := p.remote
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	document, err := remote.session.Document(ctx, remote.context)
	if err != nil {
		return err
	}
	if p.closed.Load() {
		return fmt.Errorf("浏览器标签已关闭")
	}
	if document.URL != remote.documentURL {
		return p.navigateMullvad(remote.documentURL, false)
	}
	p.internalPage = false
	p.failure = nil
	p.invalidateGeckoTabOrder()
	p.loading.Store(false)
	remote.state.Loading = false
	if w := p.host.tunnelWindows[p.tunnelID]; w != nil && w.activeTab() != nil && w.activeTab().page == p {
		if err := p.SetVisible(true); err != nil {
			return err
		}
		p.focusContent()
	}
	p.applyMullvadDocument(document)
	return nil
}

func (p *Page) stopMullvad() error {
	remote := p.remote
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	err := remote.session.Stop(ctx, remote.context)
	if p.remote == remote && !p.closed.Load() {
		p.loading.Store(false)
		remote.state.Loading = false
		p.notifyState()
	}
	return err
}

func (p *Page) executeMullvadScript(script string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := p.remote.session.Execute(ctx, p.remote.context, script)
	if err != nil {
		return "", err
	}
	return string(result), nil
}

func (p *Page) focusContent() {
	if !p.host.visible || p.isOpeningPreset() {
		return
	}
	if p.remote != nil && !p.internalPage {
		p.remote.session.Focus()
		return
	}
	if p.controller != nil {
		_ = p.controller.MoveFocus(0)
	}
}

func (w *TunnelWindow) activateMullvadWindow(active bool) {
	if active && w.addressEditing {
		return
	}
	if tab := w.activeTab(); tab != nil && tab.page != nil && tab.page.remote != nil && !tab.page.internalPage && !tab.page.isOpeningPreset() {
		tab.page.remote.session.Activate(active)
	}
}

func (p *Page) closeMullvadPage() {
	if p.remote == nil {
		return
	}
	remote := p.remote
	delete(p.host.mullvadPages, remote.context)
	p.remote = nil
	used := false
	for _, page := range p.host.mullvadPages {
		if page.remote.session == remote.session {
			used = true
			break
		}
	}
	if used && remote.session.Interactive() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = remote.session.Call(ctx, "tab.close", map[string]string{"context": remote.context}, nil)
		return
	}
	if used {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		if remote.fileInterceptID != "" {
			_ = remote.session.Call(ctx, "network.removeIntercept", map[string]any{"intercept": remote.fileInterceptID}, nil)
		}
		if remote.guardID != "" {
			_ = remote.session.Call(ctx, "script.removePreloadScript", map[string]any{"script": remote.guardID}, nil)
		}
		_ = remote.session.Call(ctx, "browsingContext.close", map[string]any{"context": remote.context}, nil)
		cancel()
	}
	if !used {
		for key, s := range p.host.mullvadSessions {
			if s == remote.session {
				delete(p.host.mullvadSessions, key)
			}
		}
		remote.session.Close()
	}
}

// Detach all contexts of kernels used exclusively by the closing window. One
// application quit replaces N tab.close calls (which would select other pages).
// A session shared with a different window stays on the individual-tab path.
func (h *Host) takeWindowSessions(id string) []*mullvad.Session {
	exclusive := make(map[*mullvad.Session]bool)
	for _, p := range h.mullvadPages {
		s := p.remote.session
		own, seen := exclusive[s]
		exclusive[s] = p.tunnelID == id && (!seen || own)
	}
	for context, p := range h.mullvadPages {
		if exclusive[p.remote.session] {
			delete(h.mullvadPages, context)
			p.remote = nil
		}
	}
	var closing []*mullvad.Session
	for key, s := range h.mullvadSessions {
		if exclusive[s] {
			delete(h.mullvadSessions, key)
			closing = append(closing, s)
		}
	}
	return closing
}

func (h *Host) closeMullvad() {
	for _, s := range h.mullvadSessions {
		s.Close()
	}
	h.mullvadSessions = nil
	h.mullvadRejectProxy.Close()
}

func (h *Host) processMullvadEvents() {
	h.processPendingPresets()
	for _, s := range h.mullvadSessions {
		if !s.Alive() {
			for _, p := range h.mullvadPages {
				if p.remote.session == s {
					p.closeMullvadPage()
					p.showLoadFailure(p.lastNavigationURL, p.lastGet, engineUnavailable, nil)
				}
			}
			continue
		}
		h.processMullvadRequests(s)
		for _, event := range s.Drain() {
			h.handleMullvadEvent(s, event)
		}
		if s.Interactive() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		w := h.shortcutWindow(h.mullvadPages[s.ActiveContext()])
		foreground, _, _ := procGetForegroundWindow.Call()
		events, err := s.ManagementEvents(ctx, w != nil && w.window.hwnd == foreground)
		cancel()
		if err != nil {
			log.Printf("mullvad management: %v", err)
		}
		if err == nil {
			for _, event := range events {
				h.handleManagement(s, event)
			}
		}
	}
	now := time.Now()
	for _, w := range h.tunnelWindows {
		w.refreshGeckoTabOrder()
	}
	for _, p := range h.mullvadPages {
		if !p.presetDeadline.IsZero() && !now.Before(p.presetDeadline) {
			p.expirePresetResponse()
		}
	}
}

func (h *Host) handleManagement(s *mullvad.Session, event mullvad.ManagementEvent) {
	switch event.Type {
	case "address-submit":
		p := h.mullvadPages[event.Context]
		w := h.shortcutWindow(p)
		if w == nil || p.remote.session != s || w.engineNavigationPage() != p {
			return
		}
		tab := w.activeTab()
		target, valid := normalizeAddressInput(event.Text)
		var current bool
		err := p.remoteCall("chrome.addressResult", map[string]any{"context": event.Context, "text": event.Text, "valid": valid}, &current)
		if valid && current && err == nil && w.activeTab() == tab && w.engineNavigationPage() == p {
			w.navigateTabFromAddress(tab, target)
		}
	case "tab-selected":
		h.adoptGeckoSelection(s, event)
	case "popup":
		p := h.mullvadPages[event.Context]
		if p == nil || p.remote.session != s || !isNavigableTabURL(event.URL) {
			return
		}
		if w := h.tunnelWindows[p.tunnelID]; w != nil {
			opts := p.childTabOptions()
			opts.PolicyURL = p.policy.Origin()
			w.queuePopup(popupRequest{name: "新标签页", url: event.URL, opts: opts})
		}
	case "request-blocked":
		h.recordBlocked(event.URL, "请求已按浏览器访问策略阻断")
	case "favicon":
		if p := h.mullvadPages[event.Context]; p != nil && p.onFavicon != nil {
			p.onFavicon()
		}
	case "download-blocked":
		h.recordBlocked(event.URL, "下载已阻断")
	case "shortcut":
		p := h.mullvadPages[event.Context]
		if w := h.shortcutWindow(p); w != nil && p.remote.session == s {
			w.runShortcut(browserShortcut(event.Command))
		}
	}
}

func (h *Host) shortcutWindow(p *Page) *TunnelWindow {
	if p == nil || p.internalPage || p.remote == nil {
		return nil
	}
	w := h.tunnelWindows[p.tunnelID]
	if w == nil || w.closed || w.addressEditing || w.activeTab() == nil || w.activeTab().page != p {
		return nil
	}
	return w
}

func (h *Host) handleMullvadEvent(s *mullvad.Session, event mullvad.Event) {
	var params struct {
		Context    string         `json:"context"`
		Parent     string         `json:"parent"`
		URL        string         `json:"url"`
		Navigation *string        `json:"navigation"`
		IsBlocked  bool           `json:"isBlocked"`
		Document   bool           `json:"document"`
		ErrorText  string         `json:"errorText"`
		Request    mullvadRequest `json:"request"`
		Source     struct {
			Context string `json:"context"`
		} `json:"source"`
		Data struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"data"`
	}
	if json.Unmarshal(event.Params, &params) != nil {
		return
	}
	id := s.RootContext(params.Context)
	p := h.mullvadPages[id]
	switch event.Method {
	case "desktop.management":
		var e mullvad.ManagementEvent
		if json.Unmarshal(event.Params, &e) == nil {
			h.handleManagement(s, e)
		}
	case "desktop.document":
		if p != nil && p.remote.session == s && !p.internalPage && p.pendingURL == "" {
			var doc mullvad.Document
			if json.Unmarshal(event.Params, &doc) == nil && isNavigableTabURL(doc.URL) {
				p.applyMullvadDocument(doc)
			}
		}
	case mullvad.RequestPolicyEvent:
		allowed := p != nil && p.remote != nil && p.remote.session == s && p.allowMullvadRequest(params.Request, params.Document)
		if notice := turnstileLoaderNotice(params.Request.URL, allowed); notice != "" {
			log.Print("browser: ", notice)
		}
		if !allowed && p != nil {
			h.recordBlocked(params.Request.URL, "请求已按浏览器访问策略阻断")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := s.ResolveRequest(ctx, params.Context, params.Request.ID, allowed)
		cancel()
		if err != nil {
			log.Printf("mullvad request: %v", err)
		}
	case "network.beforeRequestSent":
		if params.IsBlocked {
			// The remaining BiDi intercept is restricted to file URLs.
			if p != nil {
				h.recordBlocked(params.Request.URL, "请求已按浏览器访问策略阻断")
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := s.Call(ctx, "network.failRequest", map[string]string{"request": params.Request.ID}, nil)
			cancel()
			if err != nil {
				log.Printf("mullvad file request: %v", err)
			}
		} else if p != nil && params.Context == id && params.Navigation != nil && isNavigableHTTP(params.Request.URL) {
			p.trackMullvadDocumentRequest(params.Request, *params.Navigation)
		}
	case "browsingContext.contextCreated":
		if params.Parent != "" || p != nil {
			return
		}
		// Trusted popups enter through the preload callback and the application's tab factory.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = s.Call(ctx, "browsingContext.close", map[string]any{"context": params.Context}, nil)
		cancel()
		h.recordBlocked(params.URL, "独立浏览器窗口已阻断")
	case "browsingContext.contextDestroyed":
		if p == nil || params.Context != id {
			return
		}
		if w := h.tunnelWindows[p.tunnelID]; w != nil {
			for i, tab := range w.tabs {
				if tab.page == p {
					w.closeTab(i)
					break
				}
			}
		}
	case "browsingContext.navigationStarted":
		if p == nil || params.Context != id || p.internalPage {
			return
		}
		if params.Navigation == nil || !isNavigableTabURL(params.URL) {
			return
		}
		p.remote.navigation.track(*params.Navigation, params.URL, "", p.routeDown())
		p.remote.state.Loading = true
		p.loading.Store(true)
		p.notifyState()
	case "browsingContext.historyUpdated", "browsingContext.fragmentNavigated":
		if p == nil || params.Context != id {
			return
		}
		p.recordMullvadURL(params.URL)
		p.updateMullvadDocument()
	case "browsingContext.navigationCommitted", "browsingContext.domContentLoaded", "browsingContext.load":
		if p == nil || params.Context != id || p.internalPage || p.pendingURL != "" || !isNavigableTabURL(params.URL) {
			return
		}
		if params.Navigation != nil && p.remote.navigation.id != "" && *params.Navigation != p.remote.navigation.id {
			return
		}
		if event.Method == "browsingContext.navigationCommitted" {
			// The top-level document can paint while scripts and other resources are still loading.
			if p.isOpeningPreset() {
				p.recordMullvadURL(params.URL)
				p.endPresetOpening()
			}
			return
		}
		p.remote.state.Loading = false
		p.loading.Store(false)
		p.recordMullvadURL(params.URL)
		if event.Method == "browsingContext.domContentLoaded" {
			p.updateMullvadDocument()
		}
		p.endPresetOpening()
	case "browsingContext.navigationFailed", "network.fetchError":
		if p == nil || params.Context != id || params.Navigation == nil || p.internalPage || p.pendingURL != "" || params.ErrorText == "NS_BINDING_ABORTED" {
			return
		}
		attempt := p.remote.navigation
		target := params.URL
		if event.Method == "network.fetchError" {
			target = params.Request.URL
		}
		if attempt.id != *params.Navigation || !isNavigableTabURL(attempt.url) || (target != "" && !sameRequestURL(target, attempt.url)) {
			return
		}
		p.remote.state.Loading = false
		p.showLoadFailure(attempt.url, attempt.method == "GET", p.networkFailure(attempt.routeInterrupted), nil)
	case "script.message":
		p = h.mullvadPages[s.RootContext(params.Source.Context)]
		if p == nil || params.Data.Type != "string" {
			return
		}
		var message struct {
			Type          string   `json:"type"`
			Title         string   `json:"title"`
			URL           string   `json:"url"`
			Icon          string   `json:"icon"`
			UserInitiated bool     `json:"userInitiated"`
			URLs          []string `json:"urls"`
		}
		if json.Unmarshal([]byte(params.Data.Value), &message) != nil {
			return
		}
		switch message.Type {
		case "popup":
			if !message.UserInitiated || !isNavigableTabURL(message.URL) {
				h.recordBlocked(message.URL, "无用户手势的新窗口已阻断")
				return
			}
			if window := h.tunnelWindows[p.tunnelID]; window != nil {
				opts := p.childTabOptions()
				opts.PolicyURL = p.policy.Origin()
				window.queuePopup(popupRequest{name: "新标签页", url: message.URL, opts: opts})
			}
			return
		case "save-grant":
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			_ = s.GrantDownload(ctx, params.Source.Context, message.URLs)
			cancel()
			return
		}
		if message.Type == "document" {
			if params.Source.Context != p.remote.context || p.internalPage || !isNavigableTabURL(message.URL) {
				return
			}
			p.recordMullvadURL(message.URL)
			if p.onTitle != nil {
				p.onTitle(message.Title)
			}
		}
	}
}

func (p *Page) recordMullvadURL(target string) {
	if p.remote == nil || p.internalPage || !isNavigableTabURL(target) {
		return
	}
	if p.remote.documentURL == "" {
		p.invalidateGeckoTabOrder()
	}
	p.remote.documentURL = target
	p.remote.state.URL = target
	p.URL = target
	p.lastNavigationURL = target
	p.notifyState()
}

func (p *Page) updateMullvadDocument() {
	if p.remote == nil || p.internalPage {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	state, err := p.remote.session.Document(ctx, p.remote.context)
	if err == nil {
		p.applyMullvadDocument(state)
	}
}

func (p *Page) applyMullvadDocument(state mullvad.Document) {
	if p.remote == nil || p.internalPage {
		return
	}
	p.remote.state.CanGoBack = state.CanGoBack
	p.remote.state.CanGoForward = state.CanGoForward
	p.recordMullvadURL(state.URL)
	if p.onTitle != nil {
		p.onTitle(state.Title)
	}
}

// Only an acknowledged policy can be reused. A failed change remains pending,
// and blocks new document navigation until the engine accepts it.
func (p *Page) ensurePermissionPolicy() error {
	remote := p.remote
	if remote == nil || remote.policyApplied {
		return nil
	}
	if remote.applyingPolicy {
		return fmt.Errorf("标签页权限正在应用")
	}
	remote.applyingPolicy = true
	defer func() { remote.applyingPolicy = false }()
	origin, allowed := p.permissionOrigin, p.allowedPermissions
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := remote.session.SetPermissions(ctx, remote.context, origin, allowed, p.allowWebRTC); err != nil {
		return err
	}
	if !remote.session.Interactive() {
		if err := p.installDiagnosticGuard(origin, allowed); err != nil {
			return err
		}
		values, _ := json.Marshal(allowed)
		if _, err := p.executeMullvadScript("window.__shanshuiPermissionUpdate?.(" + string(values) + ")"); err != nil {
			return err
		}
	}
	if p.remote != remote || origin != p.permissionOrigin || !maps.Equal(allowed, p.allowedPermissions) {
		return fmt.Errorf("标签页权限在应用期间已更改")
	}
	remote.policyApplied = true
	return nil
}

//go:embed mullvad_preload.js
var mullvadPreloadScript string

//go:embed mullvad_permissions.js
var mullvadPermissionScript string

func (p *Page) installDiagnosticGuard(siteOrigin string, allowed map[string]bool) error {
	remote := p.remote
	// Scoped to the top-level context, so temporary site permissions stay independent.
	permissions, _ := json.Marshal(allowed)
	origin, _ := json.Marshal(siteOrigin)
	script := strings.NewReplacer("{{permissions}}", string(permissions), "{{origin}}", string(origin)).Replace(mullvadPermissionScript)
	if !p.allowWebRTC {
		script += strings.ReplaceAll(strings.ReplaceAll(privacyGuardScript, "writable: false", "writable: true"), "configurable: false", "configurable: true")
	}
	declaration := "()=>{" + script + "}"
	if remote.guardID != "" {
		if err := p.remoteCall("script.removePreloadScript", map[string]any{"script": remote.guardID}, nil); err != nil {
			return err
		}
		remote.guardID = ""
		if p.closed.Load() {
			return fmt.Errorf("浏览器标签已关闭")
		}
	}
	var result struct {
		Script string `json:"script"`
	}
	if err := p.remoteCall("script.addPreloadScript", map[string]any{"functionDeclaration": declaration, "contexts": []string{remote.context}}, &result); err != nil {
		return err
	}
	remote.guardID = result.Script
	return nil
}

func (h *Host) processMullvadRequests(s *mullvad.Session) {
	for _, event := range s.DrainRequests() {
		h.handleMullvadEvent(s, event)
	}
}
