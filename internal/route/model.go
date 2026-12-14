package route

import (
	"fmt"
	"net"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
)

const (
	HopServer = "server"
	HopProxy  = "proxy"
	HopTor    = "tor"

	// MaxExplicitHops is the save-time limit for a newly authored Route.
	// Migration may produce routes with more explicit hops (up to
	// MaxExpandedHops after expansion).
	MaxExplicitHops = 8
	// MaxExpandedHops bounds the recursive expansion of first-hop entry
	// routes. It is intentionally higher than MaxExplicitHops so legacy
	// nested chains remain loadable.
	MaxExpandedHops = 12

	// LocalBrowserID is the logical identity of the local-only browser.
	LocalBrowserID = "__local__"

	ProxyTypeSOCKS5 = "socks5"

	AuthPassword = "password"
	AuthKey      = "key"
)

// Server is an SSH endpoint. UpstreamRouteID, when set, describes how the
// local machine reaches this server; it applies when the server is the first
// hop of a Route or is used directly by a Forward.
type Server struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	User            string `json:"user"`
	AuthType        string `json:"authType"`
	Password        string `json:"password,omitempty"`
	KeyPath         string `json:"keyPath,omitempty"`
	KeyPassphrase   string `json:"keyPassphrase,omitempty"`
	UpstreamRouteID string `json:"upstreamRouteId,omitempty"`
	// AutoConnect controls whether the app connects this server when it starts.
	// A missing value keeps the legacy enabled default. An explicit value is
	// retained so the manager can distinguish a saved connection choice from
	// implicit direct access to a downstream endpoint. A manual stop is never
	// persisted.
	AutoConnect    *bool  `json:"autoConnect,omitempty"`
	LegacyTunnelID string `json:"legacyTunnelId,omitempty"`
}

// AutoConnectEnabled reports whether the server connects when the app starts.
func (s Server) AutoConnectEnabled() bool {
	return s.AutoConnect == nil || *s.AutoConnect
}

// Proxy is a SOCKS5 endpoint. UpstreamRouteID has the same first-hop
// semantics as Server.UpstreamRouteID.
type Proxy struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Type            string `json:"type"`
	Host            string `json:"host"`
	Port            int    `json:"port"`
	Username        string `json:"username,omitempty"`
	Password        string `json:"password,omitempty"`
	UpstreamRouteID string `json:"upstreamRouteId,omitempty"`
	LegacySavedID   string `json:"legacySavedProxyId,omitempty"`
}

type RouteHop struct {
	Kind string `json:"kind"` // server | proxy | tor
	ID   string `json:"id"`
}

// The built-in Tor node has no user-supplied endpoint.
func (h RouteHop) validKind() bool {
	return h.Kind == HopServer || h.Kind == HopProxy || (h.Kind == HopTor && h.ID == HopTor)
}

// Route is an ordered path. The last hop is the egress. Only the first hop's
// UpstreamRouteID is expanded; intermediate hops are reached from the
// previous hop.
type Route struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Hops           []RouteHop `json:"hops"`
	LegacyTunnelID string     `json:"legacyTunnelId,omitempty"`
}

// ForwardRule is a local listener bound to one Server. It is not a Route hop
// and has no separate exit chain.
type ForwardRule struct {
	ID             string `json:"id"`
	Name           string `json:"name,omitempty"`
	ServerID       string `json:"serverId"`
	LocalPort      int    `json:"localPort"`
	RemoteHost     string `json:"remoteHost"`
	RemotePort     int    `json:"remotePort"`
	AutoStart      bool   `json:"autoStart,omitempty"`
	LegacyTunnelID string `json:"legacyTunnelId,omitempty"`
}

type BrowserSessionRestoreMode string

const (
	SessionRestoreAsk    BrowserSessionRestoreMode = "ask"
	SessionRestoreAlways BrowserSessionRestoreMode = "always"
	SessionRestoreNever  BrowserSessionRestoreMode = "never"
)

func NormalizeSessionRestoreMode(mode BrowserSessionRestoreMode) BrowserSessionRestoreMode {
	switch mode {
	case SessionRestoreAlways, SessionRestoreNever:
		return mode
	default:
		return SessionRestoreAsk
	}
}

// Browser is an independent identity bound to a Route. An empty RouteID allows local origins.
type Browser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	RouteID  string `json:"routeId,omitempty"`
	TimeZone string `json:"timeZone,omitempty"`
	// DisableDomainWhitelist turns off domain checks for this browser's external
	// traffic. It has no effect on a local-only browser, which has no external
	// route. The zero value keeps the whitelist on, so saved browsers need no
	// migration, and old builds that ignore the key fail closed to the whitelist.
	DisableDomainWhitelist bool                      `json:"disableDomainWhitelist,omitempty"`
	RestoreTemporaryTabs   bool                      `json:"restoreTemporaryTabs,omitempty"`
	SessionRestoreMode     BrowserSessionRestoreMode `json:"sessionRestoreMode,omitempty"`
	LegacyTunnelID         string                    `json:"legacyTunnelId,omitempty"`
}

func (b Browser) EffectiveSessionRestoreMode() BrowserSessionRestoreMode {
	return NormalizeSessionRestoreMode(b.SessionRestoreMode)
}

// DomainWhitelistOff reports whether this browser skips the domain whitelist.
// Only a browser bound to a route has external traffic, so a local-only browser
// always reports false and keeps its loopback-only policy.
func (b Browser) DomainWhitelistOff() bool {
	return b.DisableDomainWhitelist && b.RouteID != "" && b.ID != LocalBrowserID
}

func ValidHost(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" || strings.Contains(host, "://") || strings.Contains(host, "@") {
		return false
	}
	if strings.ContainsAny(host, " \t\r\n") {
		return false
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		return net.ParseIP(strings.Trim(host, "[]")) != nil
	}
	return true
}

func ValidPort(port int) bool { return port >= 1 && port <= 65535 }

func (s Server) ValidateShape() error {
	if strings.TrimSpace(s.ID) == "" {
		return fmt.Errorf("server id is required")
	}
	if !ValidHost(s.Host) {
		return fmt.Errorf("server host is invalid")
	}
	if !ValidPort(s.Port) {
		return fmt.Errorf("server port is invalid")
	}
	if strings.TrimSpace(s.User) == "" {
		return fmt.Errorf("server user is required")
	}
	switch s.AuthType {
	case AuthPassword, AuthKey:
	default:
		return fmt.Errorf("server auth type %q is unsupported", s.AuthType)
	}
	return nil
}

func (p Proxy) ValidateShape() error {
	if strings.TrimSpace(p.ID) == "" {
		return fmt.Errorf("proxy id is required")
	}
	if p.Type != ProxyTypeSOCKS5 {
		return fmt.Errorf("proxy type %q is unsupported", p.Type)
	}
	if !ValidHost(p.Host) {
		return fmt.Errorf("proxy host is invalid")
	}
	if !ValidPort(p.Port) {
		return fmt.Errorf("proxy port is invalid")
	}
	return nil
}

func (r Route) ValidateShape() error {
	if strings.TrimSpace(r.ID) == "" {
		return fmt.Errorf("route id is required")
	}
	if len(r.Hops) == 0 {
		return fmt.Errorf("route is empty")
	}
	if len(r.Hops) > MaxExplicitHops {
		return fmt.Errorf("route has too many hops (%d > %d)", len(r.Hops), MaxExplicitHops)
	}
	for i, hop := range r.Hops {
		if !hop.validKind() {
			return fmt.Errorf("route hop %d has unsupported kind %q", i, hop.Kind)
		}
		if strings.TrimSpace(hop.ID) == "" {
			return fmt.Errorf("route hop %d has empty id", i)
		}
	}
	return nil
}

func (f ForwardRule) ValidateShape() error {
	if strings.TrimSpace(f.ID) == "" {
		return fmt.Errorf("forward id is required")
	}
	if strings.TrimSpace(f.ServerID) == "" {
		return fmt.Errorf("forward server id is required")
	}
	if !ValidPort(f.LocalPort) {
		return fmt.Errorf("forward local port is invalid")
	}
	if !ValidHost(f.RemoteHost) {
		return fmt.Errorf("forward remote host is invalid")
	}
	if !ValidPort(f.RemotePort) {
		return fmt.Errorf("forward remote port is invalid")
	}
	return nil
}

func (b Browser) ValidateShape() error {
	if strings.TrimSpace(b.ID) == "" {
		return fmt.Errorf("browser id is required")
	}
	if !browseridentity.ValidTimeZone(b.TimeZone) {
		return fmt.Errorf("请选择受支持的网站时区")
	}
	return nil
}
