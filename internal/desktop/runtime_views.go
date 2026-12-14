package desktop

import (
	"fmt"
	"log"
	"net/url"
	"slices"
	"sort"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/forwardgroup"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"golang.org/x/crypto/ssh"
)

type ServerView struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Host            string            `json:"host"`
	Port            int               `json:"port"`
	User            string            `json:"user"`
	AuthType        string            `json:"authType"`
	KeyPath         string            `json:"keyPath,omitempty"`
	UpstreamRouteID string            `json:"upstreamRouteId,omitempty"`
	HasPassword     bool              `json:"hasPassword,omitempty"`
	HasKey          bool              `json:"hasKey,omitempty"`
	Fingerprint     string            `json:"fingerprint,omitempty"`
	Status          string            `json:"status"`
	Error           string            `json:"error,omitempty"`
	AutoConnect     bool              `json:"autoConnect"`
	OwnSession      bool              `json:"ownSession"`
	ConnectedAt     int64             `json:"connectedAt,omitempty"`
	HasConnected    bool              `json:"hasConnected,omitempty"`
	RetryAt         int64             `json:"retryAt,omitempty"`
	RetryCount      int               `json:"retryCount,omitempty"`
	ActiveSessions  int               `json:"activeSessions,omitempty"`
	UsedBy          []route.Reference `json:"usedBy,omitempty"`
	LegacyTunnelID  string            `json:"legacyTunnelId,omitempty"`
}

type RouteProxyView struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Type            string            `json:"type"`
	Host            string            `json:"host"`
	Port            int               `json:"port"`
	Username        string            `json:"username,omitempty"`
	UpstreamRouteID string            `json:"upstreamRouteId,omitempty"`
	HasPassword     bool              `json:"hasPassword,omitempty"`
	UsedBy          []route.Reference `json:"usedBy,omitempty"`
}

type ExpandedHopView struct {
	Kind          string `json:"kind"`
	ID            string `json:"id"`
	Name          string `json:"name"`
	Address       string `json:"address,omitempty"`
	OriginRouteID string `json:"originRouteId,omitempty"`
	Depth         int    `json:"depth"`
	Inserted      bool   `json:"inserted"`
	Index         int    `json:"index"`
}

type RouteView struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Hops     []route.RouteHop  `json:"hops"`
	Expanded []ExpandedHopView `json:"expanded,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
	UsedBy   []route.Reference `json:"usedBy,omitempty"`
	Error    string            `json:"error,omitempty"`
}

type ForwardView struct {
	forwardgroup.ForwardStatus
	ServerName string `json:"serverName,omitempty"`
}

type BrowserView struct {
	FixedLocal             bool                            `json:"fixedLocal,omitempty"`
	IconLabel              string                          `json:"iconLabel"`
	IconColor              string                          `json:"iconColor"`
	ID                     string                          `json:"id"`
	Name                   string                          `json:"name"`
	RouteID                string                          `json:"routeId,omitempty"`
	RouteName              string                          `json:"routeName,omitempty"`
	LocalOnly              bool                            `json:"localOnly"`
	HostKey                string                          `json:"hostKey,omitempty"`
	Status                 string                          `json:"status"`
	Error                  string                          `json:"error,omitempty"`
	TorBootstrap           *int                            `json:"torBootstrap,omitempty"`
	Sites                  []SiteView                      `json:"sites,omitempty"`
	Whitelist              []string                        `json:"whitelist,omitempty"`
	DisableDomainWhitelist bool                            `json:"disableDomainWhitelist"`
	RestoreTemporaryTabs   bool                            `json:"restoreTemporaryTabs"`
	SessionRestoreMode     route.BrowserSessionRestoreMode `json:"sessionRestoreMode"`
	TimeZone               string                          `json:"timeZone,omitempty"`
	LegacyID               string                          `json:"legacyTunnelId,omitempty"`
}

func (d *desktopApp) routeSnapshot() route.Snapshot {
	if d.store == nil {
		return route.NewSnapshot(nil, nil, nil, nil, nil)
	}
	return route.NewSnapshot(
		d.store.Servers(), d.store.Proxies(), d.store.Routes(),
		d.store.ForwardRules(), d.store.Browsers(),
	)
}

func (d *desktopApp) serverViews() []ServerView {
	if d.store == nil {
		return nil
	}
	blocked := serversWithDirectDownstreamPaths(d.routeSnapshot())
	out := make([]ServerView, 0)
	for _, server := range d.store.Servers() {
		status, errText, active, connectedAt, hasConnected := d.serverRuntimeStatus(server.ID)
		retryAt := int64(0)
		retryCount := 0
		ownSession := false
		if own, ok := d.serverOwnStatus(server.ID); ok {
			ownSession = true
			status = d.wireStatus(own.State)
			errText = own.Error
			retryAt = own.RetryAt
			retryCount = own.RetryCount
			hasConnected = own.HasConnected
			connectedAt = serverHopConnectedAt(own, server.ID)
		} else if d.serverStoppedFlag(server.ID) {
			status = "stopped"
			errText = ""
		} else if status == "idle" && d.settings.AutoConnectOnLaunch && server.AutoConnectEnabled() {
			if reason := d.serverAutoConnectReason(server, blocked); reason != "" {
				status, errText = "blocked", reason
			}
		}
		if status != "connected" {
			connectedAt = 0
		}
		address := fmt.Sprintf("%s:%d", server.Host, server.Port)
		view := ServerView{
			ID: server.ID, Name: server.Name, Host: server.Host, Port: server.Port,
			User: server.User, AuthType: server.AuthType, KeyPath: server.KeyPath,
			UpstreamRouteID: server.UpstreamRouteID,
			HasPassword:     server.Password != "",
			HasKey:          server.AuthType == route.AuthKey || server.KeyPath != "",
			Fingerprint:     d.knownHostFingerprint(address),
			Status:          status, Error: errText, ActiveSessions: active,
			AutoConnect:    server.AutoConnectEnabled(),
			OwnSession:     ownSession,
			ConnectedAt:    connectedAt,
			HasConnected:   hasConnected,
			RetryAt:        retryAt,
			RetryCount:     retryCount,
			UsedBy:         d.routeManagerReferences(server.ID, "server"),
			LegacyTunnelID: server.LegacyTunnelID,
		}
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktopApp) routeProxyViews() []RouteProxyView {
	if d.store == nil {
		return nil
	}
	out := make([]RouteProxyView, 0)
	for _, proxy := range d.store.Proxies() {
		out = append(out, RouteProxyView{
			ID: proxy.ID, Name: proxy.Name, Type: proxy.Type, Host: proxy.Host, Port: proxy.Port,
			Username: proxy.Username, UpstreamRouteID: proxy.UpstreamRouteID,
			HasPassword: proxy.Password != "",
			UsedBy:      d.routeManagerReferences(proxy.ID, "proxy"),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktopApp) routeViews() []RouteView {
	if d.store == nil {
		return nil
	}
	resolver := d.routeSnapshot()
	out := make([]RouteView, 0)
	for _, r := range d.store.Routes() {
		view := RouteView{ID: r.ID, Name: r.Name, Hops: append([]route.RouteHop(nil), r.Hops...)}
		if d.routeManager != nil {
			view.UsedBy = d.routeManager.RouteReferences(r.ID)
		}
		expanded, warnings, err := route.ExpandRoute(r, resolver)
		if err != nil {
			view.Error = err.Error()
		}
		for _, hop := range expanded {
			view.Expanded = append(view.Expanded, ExpandedHopView{
				Kind: hop.Kind, ID: hop.ID, Name: hop.Name, Address: hop.Address,
				OriginRouteID: hop.OriginRouteID, Depth: hop.Depth, Inserted: hop.Inserted, Index: hop.Index,
			})
		}
		for _, warning := range warnings {
			view.Warnings = append(view.Warnings, warning.Message)
		}
		out = append(out, view)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktopApp) forwardViews() []ForwardView {
	if d.forwards == nil {
		return nil
	}
	names := map[string]string{}
	if d.store != nil {
		for _, server := range d.store.Servers() {
			names[server.ID] = server.Name
		}
	}
	blocked := serversWithDirectDownstreamPaths(d.routeSnapshot())
	statuses := d.forwards.Statuses()
	out := make([]ForwardView, 0, len(statuses))
	for _, status := range statuses {
		if !status.Running && status.Error == "" && status.AutoStart && d.settings.AutoConnectOnLaunch && !d.serverStoppedFlag(status.ServerID) {
			if server, ok := d.findServer(status.ServerID); ok {
				status.Error = d.serverAutoConnectReason(server, blocked)
			}
		}
		out = append(out, ForwardView{ForwardStatus: status, ServerName: names[status.ServerID]})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (d *desktopApp) browserSummary(browser route.Browser) BrowserView {
	view := BrowserView{
		ID: browser.ID, Name: browser.Name, RouteID: browser.RouteID, Status: "stopped",
		LocalOnly: browser.RouteID == "" || browser.ID == browseridentity.LocalID,
	}
	if rt := d.browserRuntimeByID(browser.ID); rt != nil {
		status := rt.Status()
		view.Status = d.browserWireStatus(status)
		view.Error = status.Error
		for _, hop := range status.Hops {
			if hop.Kind == route.HopTor && hop.State == string(route.HopConnecting) && hop.Bootstrap != nil {
				view.TorBootstrap = hop.Bootstrap
				break
			}
		}
	} else if view.LocalOnly {
		view.Status = "local"
	}
	return view
}

func (d *desktopApp) browserViews() []BrowserView {
	if d.store == nil {
		return nil
	}
	routes := map[string]string{}
	for _, r := range d.store.Routes() {
		routes[r.ID] = r.Name
	}
	whitelists := d.store.BrowserWhitelists()
	browsers := d.store.Browsers()
	out := make([]BrowserView, 0, len(browsers))
	byID := make(map[string]int, len(browsers))
	for _, browser := range browsers {
		view := d.browserSummary(browser)
		view.FixedLocal = browser.ID == browseridentity.LocalID
		if view.FixedLocal {
			view.RouteID = ""
		}
		color := browseridentity.IconColor(browser.ID)
		view.IconColor = fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B)
		view.IconLabel = browseridentity.IconLabel(browser.Name)
		view.RouteName = routes[view.RouteID]
		view.HostKey = browseridentity.For(browser.ID, browser.RouteID).HostKey
		view.LegacyID = browser.LegacyTunnelID
		view.Whitelist = browserpolicy.NormalizeValues(whitelists[browser.ID])
		view.DisableDomainWhitelist = browser.DomainWhitelistOff()
		view.SessionRestoreMode = browser.EffectiveSessionRestoreMode()
		view.RestoreTemporaryTabs = browser.RestoreTemporaryTabs
		view.TimeZone = browser.TimeZone
		byID[browser.ID] = len(out)
		out = append(out, view)
	}
	for _, site := range d.store.Sites() {
		if i, ok := byID[profile.SiteBrowserID(site)]; ok {
			view := &out[i]
			view.Sites = append(view.Sites, d.siteView(site, view.Status))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktopApp) siteView(site profile.Site, browserStatus string) SiteView {
	return SiteView{
		ID: site.ID, Name: site.Name, TunnelID: site.TunnelID, BrowserID: profile.SiteBrowserID(site),
		URL: site.URL, KeepLogin: site.KeepLogin, LoginMode: site.LoginMode,
		AllowHosts:         append([]string(nil), site.AllowHosts...),
		AllowedPermissions: append([]string(nil), site.AllowedPermissions...),
		AllowWebRTC:        site.AllowWebRTC, TunnelStatus: browserStatus,
	}
}

func (d *desktopApp) siteKeepLogin(site profile.Site) bool {
	switch site.LoginMode {
	case "persist":
		return true
	case "ephemeral":
		return false
	case "inherit":
		return d.settings.DefaultKeepLogin
	default:
		return site.KeepLogin
	}
}

func (d *desktopApp) emitBrowserError(message string) {
	log.Printf("browser error: %s", message)
	if d.app != nil {
		d.app.Event.Emit("browser:error", map[string]string{"message": message})
	}
}

func normalizePermissions(values []string) []string {
	aliases := map[string]string{
		"camera":     "camera",
		"microphone": "microphone", "mic": "microphone",
		"geolocation": "geolocation", "geo": "geolocation",
		"notifications": "notifications", "notification": "notifications",
		"clipboard": "clipboard", "clipboard_read": "clipboard",
	}
	seen := map[string]bool{}
	for _, value := range values {
		key := strings.ToLower(strings.TrimSpace(value))
		if normalized, ok := aliases[key]; ok {
			seen[normalized] = true
		}
	}
	order := []string{"camera", "microphone", "geolocation", "notifications", "clipboard"}
	out := make([]string, 0, len(seen))
	for _, name := range order {
		if seen[name] {
			out = append(out, name)
		}
	}
	return out
}

func normalizeLoginMode(mode string, keepLogin bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "inherit":
		return "inherit"
	case "persist":
		return "persist"
	case "ephemeral":
		return "ephemeral"
	default:
		if keepLogin {
			return "persist"
		}
		return "ephemeral"
	}
}

func (d *desktopApp) browserByID(id string) (route.Browser, bool) {
	if d.store == nil || id == "" {
		return route.Browser{}, false
	}
	for _, browser := range d.store.Browsers() {
		if browser.ID == id {
			return browser, true
		}
	}
	return route.Browser{}, false
}

func (d *desktopApp) browserRuntimeByID(id string) *browserruntime.Runtime {
	d.runtimeMu.Lock()
	defer d.runtimeMu.Unlock()
	return d.browserRuntimes[id]
}

func (d *desktopApp) browserDisplay(id string) (string, string) {
	browser, ok := d.browserByID(id)
	if !ok {
		return "", "stopped"
	}
	return browser.Name, d.browserDisplayStatus(browser)
}

func (d *desktopApp) browserDisplayStatus(browser route.Browser) string {
	if browser.RouteID == "" || browser.ID == browseridentity.LocalID {
		return "local"
	}
	if rt := d.browserRuntimeByID(browser.ID); rt != nil {
		status := rt.Status()
		wire := d.browserWireStatus(status)
		if !status.HasConnected && status.State == string(route.StateConnecting) {
			for _, hop := range status.Hops {
				if hop.Kind == route.HopTor && hop.State == string(route.HopConnecting) && hop.Bootstrap != nil {
					wire = fmt.Sprintf("tor-connecting:%d", *hop.Bootstrap)
					break
				}
			}
		}
		// In the startup window distinguish retrying the first handshake from a lost connection.
		if wire == "connecting" && status.RetryCount > 0 {
			wire = "initial-retry"
		}
		return wire
	}
	return "failed"
}

func (d *desktopApp) browserExists(id string) bool {
	_, ok := d.browserByID(id)
	return ok
}

func (d *desktopApp) browserAllowedHosts(browserID string) []string {
	if d.store == nil || browserID == "" {
		return nil
	}
	hosts := append([]string(nil), d.store.BrowserWhitelist(browserID)...)
	for _, site := range d.store.Sites() {
		if profile.SiteBrowserID(site) != browserID {
			continue
		}
		if parsed, err := url.Parse(site.URL); err == nil {
			host := parsed.Hostname()
			if host != "" && !browserpolicy.IsLoopback(host) {
				hosts = append(hosts, host)
			}
		}
	}
	return browserpolicy.NormalizeValues(hosts)
}

func (d *desktopApp) browserForwardOrigins(browserID string) []string {
	if d.store == nil || d.forwards == nil || browserID == "" {
		return nil
	}
	browser, ok := d.browserByID(browserID)
	if !ok || browser.RouteID == "" {
		return nil
	}
	expanded, _, err := route.ExpandRouteID(browser.RouteID, d.routeSnapshot())
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, hop := range expanded {
		if hop.Kind != route.HopServer {
			continue
		}
		for _, origin := range d.forwards.RunningOrigins(hop.ID) {
			if seen[origin] {
				continue
			}
			seen[origin] = true
			out = append(out, origin)
		}
	}
	sort.Strings(out)
	return out
}

// browserLocalOrigins is shared by live tab navigation and session restoration.
func (d *desktopApp) browserLocalOrigins(browserID string, forwards []string) []string {
	origins := slices.Clone(forwards)
	if d.store != nil {
		for _, site := range d.store.Sites() {
			if profile.SiteBrowserID(site) != browserID {
				continue
			}
			u, err := url.Parse(site.URL)
			if err == nil && (u.Scheme == "http" || u.Scheme == "https") && browserpolicy.IsLoopback(u.Hostname()) {
				origins = append(origins, browserpolicy.Origin(u))
			}
		}
	}
	slices.Sort(origins)
	return slices.Compact(origins)
}

func (d *desktopApp) homeDataForBrowser(browserID string, forwardOrigins []string) browserprotocol.HomeData {
	var home browserprotocol.HomeData
	if d.store == nil {
		return home
	}
	for _, site := range d.store.Sites() {
		if profile.SiteBrowserID(site) != browserID {
			continue
		}
		settings := d.browserSiteSettings(site)
		home.Bookmarks = append(home.Bookmarks, browserprotocol.HomeLink{Name: site.Name, URL: site.URL, Site: &settings})
	}
	home.Whitelist = browserpolicy.NormalizeValues(d.store.BrowserWhitelist(browserID))
	if browser, ok := d.browserByID(browserID); ok {
		home.WhitelistOff = browser.DomainWhitelistOff()
	}
	for _, origin := range forwardOrigins {
		if !strings.HasPrefix(origin, "http://") {
			continue
		}
		home.Forwards = append(home.Forwards, browserprotocol.HomeLink{Name: strings.TrimPrefix(origin, "http://"), URL: origin})
	}
	return home
}

func serverHopConnectedAt(status route.Status, serverID string) int64 {
	for _, hop := range status.Hops {
		if hop.Kind == route.HopServer && hop.ID == serverID {
			return hop.ConnectedAt
		}
	}
	return 0
}

func (d *desktopApp) serverRuntimeStatus(serverID string) (string, string, int, int64, bool) {
	var states []route.HopStatus
	var hasConnected bool
	if d.forwards != nil {
		if status, ok := d.forwards.SessionStatus(serverID); ok {
			hasConnected = status.HasConnected
			for _, hop := range status.Hops {
				if hop.Kind == route.HopServer && hop.ID == serverID {
					states = append(states, hop)
					break
				}
			}
		}
	}
	d.runtimeMu.Lock()
	runtimes := make([]*browserruntime.Runtime, 0, len(d.browserRuntimes))
	for _, rt := range d.browserRuntimes {
		runtimes = append(runtimes, rt)
	}
	d.runtimeMu.Unlock()
	for _, rt := range runtimes {
		session := rt.Session()
		if session == nil {
			continue
		}
		status := session.Status()
		for _, hop := range status.Hops {
			if hop.Kind == route.HopServer && hop.ID == serverID {
				states = append(states, hop)
				hasConnected = hasConnected || status.HasConnected
				break
			}
		}
	}
	if len(states) == 0 {
		return "idle", "", 0, 0, false
	}
	rank := func(state string) int {
		switch state {
		case string(route.HopFailed):
			return 6
		case string(route.HopWaitingHostKey):
			return 5
		case string(route.HopRetrying), string(route.HopDegraded):
			return 4
		case string(route.HopConnecting):
			return 3
		case string(route.HopReady), string(route.HopExitUnverified):
			return 2
		default:
			return 1
		}
	}
	worst := states[0]
	var connectedAt int64
	for _, state := range states {
		if rank(state.State) > rank(worst.State) {
			worst = state
		}
		if worst.Error == "" && state.Error != "" {
			worst.Error = state.Error
		}
		if state.ConnectedAt > 0 && (connectedAt == 0 || state.ConnectedAt < connectedAt) {
			connectedAt = state.ConnectedAt
		}
	}
	return d.wireStatus(worst.State), worst.Error, len(states), connectedAt, hasConnected
}

func (d *desktopApp) wireStatus(state string) string {
	switch state {
	case string(route.StateReady):
		return "connected"
	case string(route.StateConnecting):
		return "connecting"
	case string(route.StateRetrying), string(route.StateDegraded):
		return "retrying"
	case string(route.StateWaitingHostKey):
		return "waiting"
	case string(route.StateFailed):
		return "failed"
	case string(route.StateStopped):
		return "stopped"
	default:
		return "stopped"
	}
}

func (d *desktopApp) routeManagerReferences(id, kind string) []route.Reference {
	if d.routeManager == nil {
		return nil
	}
	switch kind {
	case "server":
		return d.routeManager.ServerReferences(id)
	case "proxy":
		return d.routeManager.ProxyReferences(id)
	default:
		return nil
	}
}

func (d *desktopApp) knownHostFingerprint(address string) string {
	if d.store == nil {
		return ""
	}
	raw, ok := d.store.KnownHost(address)
	if !ok {
		return ""
	}
	key, err := ssh.ParsePublicKey(raw)
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(key)
}
