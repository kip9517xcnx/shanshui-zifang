//go:build windows

package browserhost

import (
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

type navigationHandler struct {
	page *Page
}

func (h *navigationHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *navigationHandler) AddRef() uintptr {
	return 1
}

func (h *navigationHandler) Release() uintptr {
	return 1
}

const (
	domainDecisionPrefix = "shanshui://domain-decision/"
	sessionRestorePrefix = "shanshui://session-restore/"
	loadRetryPrefix      = "shanshui://load-retry"
)

// SessionChoice is emitted when the user clicks a button on the in-browser
// session recovery card.
type SessionChoice struct {
	TunnelID string
	Restore  bool
	Remember bool
}

// DomainChoice is emitted when the user clicks a button on the in-browser
// authorization card. The management process persists the choice and grants
// the proxy token before telling the page to continue.
type DomainChoice struct {
	TunnelID string
	SiteName string
	Host     string
	URL      string
	Decision string
}

func (h *navigationHandler) NavigationStarting(_ *com.ICoreWebView2, args *com.ICoreWebView2NavigationStartingEventArgs) uintptr {
	if h == nil || h.page == nil || h.page.policy == nil {
		return 0
	}
	target, err := args.GetUri()
	if err != nil || !h.page.navigationAllowed(target, navigationIsPost(args)) {
		_ = args.PutCancel(true)
	}
	return 0
}

func (p *Page) navigationAllowed(target string, post bool) bool {
	if strings.HasPrefix(target, domainDecisionPrefix) {
		p.handleDomainDecisionURI(target)
		return false
	}
	if strings.HasPrefix(target, sessionRestorePrefix) {
		p.handleSessionRestoreURI(target)
		return false
	}
	if target == loadRetryPrefix {
		if f := p.failure; f != nil && f.canRetry {
			f.manualRetry = true
		}
		return false
	}
	parsed, parseErr := url.Parse(target)
	if parseErr == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
		p.internalPage = false
		p.failure = nil
		p.lastGet = !post
	}
	if p.siteName == "__home__" && strings.HasPrefix(target, homeOpenMarker) {
		p.handleHomeOpenMarker(target)
		return false
	}
	p.loading.Store(true)
	p.notifyState()
	if parseErr == nil && p.allowNextHost != "" &&
		strings.EqualFold(parsed.Hostname(), p.allowNextHost) {
		p.allowNextHost = ""
		if parsed.Scheme == "http" || parsed.Scheme == "https" {
			p.lastNavigationURL = target
		}
		return true
	}
	allowed, reason := p.policy.Allows(target)
	if allowed {
		if p.pendingURL != "" && target != p.pendingURL &&
			(strings.HasPrefix(target, "http://") || strings.HasPrefix(target, "https://")) {
			p.pendingURL = ""
			p.pendingHost = ""
		}
		if parseErr == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") {
			p.lastNavigationURL = target
		}
		return true
	}
	if p.pendingURL != "" {
		p.loading.Store(false)
		p.notifyState()
		p.showBlocked(target, "另一个外部域名正在等待确认")
		return false
	}
	if shouldPromptDomain(parsed) {
		if post {
			p.loading.Store(false)
			reason := "目标域名不在当前浏览器的白名单内，POST 请求已阻断；请先在浏览器白名单中加入该域名，再重新提交"
			if p.host != nil {
				p.host.recordBlocked(target, reason)
			}
			p.showBlocked(target, reason)
			p.notifyState()
			return false
		}
		if !p.allowExternal {
			p.loading.Store(false)
			p.notifyState()
			reason := "该浏览器未绑定链路，无法访问外部网站；请先在浏览器设置中绑定链路，或只访问本地转发地址"
			if p.host != nil {
				p.host.recordBlocked(target, reason)
			}
			p.showBlocked(target, reason)
			return false
		}

		p.loading.Store(false)
		p.pendingURL = target
		p.pendingHost = parsed.Hostname()
		p.showDomainPrompt(target, parsed.Hostname())
		if p.host != nil && p.host.onDomainPrompt != nil {
			p.host.onDomainPrompt(DomainPrompt{
				TunnelID: p.tunnelID,
				SiteName: p.siteName,
				Host:     parsed.Hostname(),
				URL:      target,
			})
		}
		p.notifyState()
		return false
	}

	if p.host != nil {
		p.host.recordBlocked(target, reason)
	}
	p.showBlocked(target, reason)
	return false
}

// navigationIsPost infers a request body from the navigation headers. The
// WebView2 NavigationStarting args expose headers but not the method, so a
// non-empty Content-Type/Content-Length is the reliable signal we have. POST
// must not be offered "allow once" because replaying it as GET loses the body.
func navigationIsPost(args *com.ICoreWebView2NavigationStartingEventArgs) bool {
	headers, err := args.GetRequestHeaders()
	if err != nil || headers == nil {
		return false
	}
	defer headers.Vtbl.Release.Call(uintptr(unsafe.Pointer(headers)))
	for _, name := range []string{"Content-Type", "Content-Length"} {
		value, err := headers.GetHeader(name)
		if err != nil {
			continue
		}
		value = strings.TrimSpace(value)
		if value != "" && value != "0" {
			return true
		}
	}
	return false
}

func (p *Page) handleHomeOpenMarker(target string) {
	u, err := url.Parse(target)
	if err != nil {
		return
	}
	raw, err := base64.RawURLEncoding.DecodeString(u.Query().Get("data"))
	if err != nil {
		return
	}
	p.handleHomeURL(string(raw), u.Query().Get("site"))
}

func (p *Page) handleHomeURL(target, siteID string) {
	if p == nil || p.host == nil || p.policy == nil {
		return
	}
	parsed, err := url.Parse(target)
	if err != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return
	}
	window := p.host.tunnelWindows[p.tunnelID]
	if window == nil {
		return
	}
	if !window.homeAllowsURL(target) {
		if ok, reason := p.policy.Allows(target); !ok {
			p.host.recordBlocked(target, reason)
			return
		}
	}
	tabName := "新标签 · " + parsed.Hostname()
	opts := p.childTabOptions()
	for _, link := range window.home.Bookmarks {
		if link.URL != target || (link.Site != nil && link.Site.ID != siteID) || (link.Site == nil && siteID != "") {
			continue
		}
		tabName = link.Name
		if site := link.Site; site != nil {
			opts.SiteID, opts.PermissionOrigin = site.ID, browserpolicy.Origin(parsed)
			opts.KeepLogin, opts.Permissions, opts.AllowWebRTC = site.KeepLogin, site.Permissions, site.AllowWebRTC
		}
		window.queuePopup(popupRequest{name: tabName, url: target, opts: opts, reuse: true})
		return
	}
	if siteID != "" {
		return
	} // A stale preset link must not inherit the home identity.
	if tabName == "新标签 · "+parsed.Hostname() {
		for _, link := range window.home.Forwards {
			if link.URL == target && link.Name != "" {
				tabName = link.Name
				break
			}
		}
	}
	window.queuePopup(popupRequest{name: tabName, url: target, opts: opts, reuse: true})
}

// handleSessionRestoreURI reports the session recovery card choice.
func (p *Page) handleSessionRestoreURI(uri string) {
	decision := strings.TrimPrefix(uri, sessionRestorePrefix)
	switch decision {
	case "restore":
		p.handleSessionRestoreChoice(true, false)
	case "discard":
		p.handleSessionRestoreChoice(false, false)
	}
}

func (p *Page) handleSessionRestoreChoice(restore, remember bool) {
	if p == nil || p.host == nil || p.siteName != "__home__" {
		return
	}
	window := p.host.tunnelWindows[p.tunnelID]
	if window == nil || !window.sessionPromptVisible {
		return
	}
	if p.host.onSessionChoice != nil {
		p.host.onSessionChoice(SessionChoice{TunnelID: p.tunnelID, Restore: restore, Remember: remember})
	}
}

// shouldPromptDomain identifies a top-level external http(s) destination that
// the user may explicitly allow. Loopback stays exact (other local ports are
// never offered) and internal WebView2 documents are handled by the policy.
func shouldPromptDomain(u *url.URL) bool {
	if u == nil || u.Hostname() == "" {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	return !browserpolicy.IsLoopback(u.Hostname())
}

type webResourceHandler struct {
	page *Page
}

func (h *webResourceHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *webResourceHandler) AddRef() uintptr {
	return 1
}

func (h *webResourceHandler) Release() uintptr {
	return 1
}

func (h *webResourceHandler) WebResourceRequested(_ *com.ICoreWebView2, args *com.ICoreWebView2WebResourceRequestedEventArgs) uintptr {
	if h == nil || h.page == nil || h.page.policy == nil || h.page.env == nil {
		return 0
	}
	request, err := args.GetRequest()
	if err != nil {
		return 0
	}
	defer request.Vtbl.Release.Call(uintptr(unsafe.Pointer(request)))
	target, err := request.GetUri()
	if err != nil {
		return 0
	}
	context, _ := args.GetResourceContext()
	// Top-level documents are handled by NavigationStarting so that the user
	// sees the blocked-page explanation rather than a raw 403 response.
	if context == com.COREWEBVIEW2_WEB_RESOURCE_CONTEXT_DOCUMENT {
		return 0
	}
	allowed, reason := h.page.policy.AllowsResource(target)
	if allowed {
		return 0
	}
	h.page.host.recordBlocked(target, reason)
	response, err := h.page.env.CreateWebResourceResponse(nil, 403, "Blocked by ShanShui", "Content-Type: text/plain; charset=utf-8")
	if err != nil {
		return 0
	}
	defer response.Vtbl.Release.Call(uintptr(unsafe.Pointer(response)))
	_ = args.PutResponse(response)
	return 0
}

// NavigationPolicy is fail-closed: the initial site origin (scheme, host and
// port) and explicitly whitelisted hosts are allowed. Whitelisted hostname
// rules also permit their descendants, matching browserpolicy.Rule.
type NavigationPolicy struct {
	mu           sync.RWMutex
	origin       string
	rules        []browserpolicy.Rule
	localOrigins map[string]bool
	allowAll     bool
}

func NewNavigationPolicy(initialURL string) (*NavigationPolicy, error) {
	return NewNavigationPolicyWithHosts(initialURL, nil)
}

func NewNavigationPolicyWithHosts(initialURL string, allowHosts []string) (*NavigationPolicy, error) {
	u, err := url.Parse(initialURL)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return nil, fmt.Errorf("invalid initial URL %q", initialURL)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("unsupported scheme %q", u.Scheme)
	}
	policy := &NavigationPolicy{origin: browserpolicy.Origin(u)}
	policy.SetAllowHosts(allowHosts)
	return policy, nil
}

// SetAllowAll turns domain whitelist checks off (true) or on (false) for this
// page. Local targets stay blocked either way; see hostAllowed.
func (p *NavigationPolicy) SetAllowAll(allow bool) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.allowAll = allow
	p.mu.Unlock()
}

// AllowAll reports whether domain whitelist checks are off for this page.
func (p *NavigationPolicy) AllowAll() bool {
	if p == nil {
		return false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.allowAll
}

// SetAllowHosts replaces the per-page host whitelist. It is safe to call while
// the page is navigating; the policy lock keeps reads consistent.
func (p *NavigationPolicy) SetAllowHosts(hosts []string) {
	if p == nil {
		return
	}
	rules := make([]browserpolicy.Rule, 0, len(hosts))
	for _, host := range browserpolicy.NormalizeValues(hosts) {
		rules = append(rules, browserpolicy.NewRule(host))
	}
	p.mu.Lock()
	p.rules = rules
	p.mu.Unlock()
}

// AddAllowHost appends one host to the live page whitelist. It does not persist
// anything; the management process owns the site configuration.
func (p *NavigationPolicy) AddAllowHost(host string) {
	if p == nil {
		return
	}
	rule := browserpolicy.NewRule(host)
	if !rule.Valid() {
		return
	}
	p.mu.Lock()
	if !browserpolicy.Allows(p.rules, rule.Value) {
		p.rules = append(p.rules, rule)
	}
	p.mu.Unlock()
}

func (p *NavigationPolicy) Origin() string {
	if p == nil {
		return ""
	}
	return p.origin
}

func (p *NavigationPolicy) hostAllowed(host string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.allowAll {
		return !browserpolicy.IsLocalTarget(host)
	}
	return browserpolicy.Allows(p.rules, host)
}

// SetLocalOrigins replaces the tunnel's allowed local site and forward origins.
func (p *NavigationPolicy) SetLocalOrigins(origins []string) {
	if p == nil {
		return
	}
	set := make(map[string]bool, len(origins))
	for _, raw := range origins {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || u.Scheme == "" || u.Host == "" {
			continue
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			continue
		}
		set[browserpolicy.Origin(u)] = true
	}
	p.mu.Lock()
	p.localOrigins = set
	p.mu.Unlock()
}

func (p *NavigationPolicy) localOriginAllowed(u *url.URL) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.localOrigins[browserpolicy.Origin(u)]
}

// targetAllowed matches the exact initial origin first, then any configured
// local forward origin. Local forwards stay bound to their exact ports; a
// non-matching loopback destination is never widened by host rules.
func (p *NavigationPolicy) targetAllowed(u *url.URL) bool {
	if browserpolicy.Origin(u) == p.origin {
		return true
	}
	if p.localOriginAllowed(u) {
		return true
	}
	if browserpolicy.IsLoopback(u.Hostname()) {
		return false
	}
	return p.hostAllowed(u.Hostname())
}

func (p *NavigationPolicy) Allows(raw string) (bool, string) {
	if raw == "" {
		return false, "空导航地址"
	}
	if strings.HasPrefix(raw, "about:blank") || strings.HasPrefix(raw, "data:text/html") {
		return true, ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false, "无效导航地址"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false, "仅允许 http/https"
	}
	if p.targetAllowed(u) {
		return true, ""
	}
	return false, "目标不在站点允许的本地 origin 或白名单内"
}

// AllowsResource applies the same origin/whitelist boundary to subresources.
// Internal data/blob/about URLs are needed for WebView2 and generated content;
// script-initiated HTTP(S) resources must stay on an allowed origin. WebSocket,
// file and other schemes are denied in this resource-policy slice.
func (p *NavigationPolicy) AllowsResource(raw string) (bool, string) {
	if strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "blob:") || strings.HasPrefix(raw, "about:") {
		return true, ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false, "无效资源地址"
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false, "仅允许 http/https 子资源"
	}
	if p.targetAllowed(u) {
		return true, ""
	}
	return false, "子资源不在站点允许的 origin 或白名单内"
}
