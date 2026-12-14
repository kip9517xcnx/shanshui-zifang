package route

import (
	"context"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"golang.org/x/crypto/ssh"
)

// Snapshot is an immutable view of the route entities used for expansion and
// diagnostics. It implements Resolver.
type Snapshot struct {
	Servers      []Server
	Proxies      []Proxy
	Routes       []Route
	ForwardRules []ForwardRule
	Browsers     []Browser

	serverMap map[string]Server
	proxyMap  map[string]Proxy
	routeMap  map[string]Route
}

func NewSnapshot(servers []Server, proxies []Proxy, routes []Route, forwards []ForwardRule, browsers []Browser) Snapshot {
	snapshot := Snapshot{
		Servers:      append([]Server(nil), servers...),
		Proxies:      append([]Proxy(nil), proxies...),
		Routes:       cloneRoutes(routes),
		ForwardRules: append([]ForwardRule(nil), forwards...),
		Browsers:     append([]Browser(nil), browsers...),
	}
	snapshot.buildMaps()
	return snapshot
}

func (s *Snapshot) buildMaps() {
	s.serverMap = make(map[string]Server, len(s.Servers))
	for _, server := range s.Servers {
		s.serverMap[server.ID] = server
	}
	s.proxyMap = make(map[string]Proxy, len(s.Proxies))
	for _, proxy := range s.Proxies {
		s.proxyMap[proxy.ID] = proxy
	}
	s.routeMap = make(map[string]Route, len(s.Routes))
	for _, route := range s.Routes {
		s.routeMap[route.ID] = route
	}
}

func (s Snapshot) Route(id string) (Route, bool) {
	r, ok := s.routeMap[id]
	return r, ok
}

func (s Snapshot) Server(id string) (Server, bool) {
	server, ok := s.serverMap[id]
	return server, ok
}

func (s Snapshot) Proxy(id string) (Proxy, bool) {
	proxy, ok := s.proxyMap[id]
	return proxy, ok
}

func (s Snapshot) AllRoutes() []Route {
	return append([]Route(nil), s.Routes...)
}

func cloneRoutes(routes []Route) []Route {
	out := make([]Route, len(routes))
	for i, r := range routes {
		out[i] = cloneRoute(r)
	}
	return out
}

func cloneRoute(r Route) Route {
	out := r
	out.Hops = append([]RouteHop(nil), r.Hops...)
	return out
}

type sessionEntry struct {
	session *Session
	refs    int
}

type Manager struct {
	mu              sync.Mutex
	snapshot        Snapshot
	auth            *sshauth.Service
	startTor        TorStarter
	keepAlive       time.Duration
	sessions        map[string]*sessionEntry
	disabledServers map[string]bool
	onStatus        func(Status)
}

func NewManager(auth *sshauth.Service) *Manager {
	return &Manager{
		auth:            auth,
		sessions:        map[string]*sessionEntry{},
		disabledServers: map[string]bool{},
	}
}

func (m *Manager) SetSnapshot(snapshot Snapshot) {
	snapshot.buildMaps()
	m.mu.Lock()
	m.snapshot = snapshot
	m.mu.Unlock()
}

func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return NewSnapshot(m.snapshot.Servers, m.snapshot.Proxies, m.snapshot.Routes, m.snapshot.ForwardRules, m.snapshot.Browsers)
}

func (m *Manager) SetTorStarter(start TorStarter) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.startTor = start
}

func (m *Manager) SetKeepAlive(seconds int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if seconds <= 0 {
		m.keepAlive = -1
		return
	}
	m.keepAlive = time.Duration(seconds) * time.Second
}

func (m *Manager) SetStatusSink(sink func(Status)) {
	m.mu.Lock()
	m.onStatus = sink
	m.mu.Unlock()
}

// Acquire shares a live session only for the same key and route. Changing
// the binding requires releasing every reference to the previous session.
func (m *Manager) Acquire(key, routeID string, onStatus func(Status)) (*Session, error) {
	if key == "" {
		return nil, fmt.Errorf("session key is required")
	}
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()
	hops, _, err := ExpandRouteID(routeID, snapshot)
	if err != nil {
		return nil, err
	}
	return m.acquireHops(key, routeID, HopConfigs(hops), onStatus)
}

// AcquireServer returns a refcounted session for the synthetic [Server] route
// used by forwards, the server panel, and SSH terminal windows.
func (m *Manager) AcquireServer(key, serverID string, onStatus func(Status)) (*Session, error) {
	if key == "" {
		return nil, fmt.Errorf("session key is required")
	}
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()
	hops, _, err := ExpandServer(serverID, snapshot)
	if err != nil {
		return nil, err
	}
	return m.acquireHops(key, "runtime:server:"+serverID, HopConfigs(hops), onStatus)
}

// SetServerDisabled closes the dependent connections of a server and blocks
// new attempts until it is enabled again. Only an explicit stop sets it; a
// server that was never started does not gate routes or forwards.
func (m *Manager) SetServerDisabled(serverID string, disabled bool) {
	if serverID == "" {
		return
	}
	m.mu.Lock()
	if m.disabledServers == nil {
		m.disabledServers = map[string]bool{}
	}
	if disabled {
		m.disabledServers[serverID] = true
	} else {
		delete(m.disabledServers, serverID)
	}
	sessions := make([]*Session, 0, len(m.sessions))
	for _, entry := range m.sessions {
		sessions = append(sessions, entry.session)
	}
	m.mu.Unlock()
	for _, session := range sessions {
		if disabled {
			session.invalidateServer(serverID)
		} else {
			session.wakeForServer(serverID)
		}
	}
}

func (m *Manager) serverAllowed(serverID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.disabledServers[serverID]
}

func (m *Manager) acquireHops(key, routeID string, hops []HopConfig, onStatus func(Status)) (*Session, error) {
	m.mu.Lock()
	if entry := m.sessions[key]; entry != nil {
		if entry.session.RouteID() != routeID {
			m.mu.Unlock()
			return nil, fmt.Errorf("此会话仍在使用原链路，请先断开再切换")
		}
		entry.refs++
		session := entry.session
		m.mu.Unlock()
		return session, nil
	}
	auth := m.auth
	keepAlive := m.keepAlive
	statusSink := onStatus
	if statusSink == nil {
		statusSink = m.onStatus
	}
	cfg := SessionConfig{
		Key: key, RouteID: routeID, Hops: hops, KeepAlive: keepAlive, OnStatus: statusSink,
		ServerAllowed: m.serverAllowed, StartTor: m.startTor,
		HostKey: func(waiter HostKeyWaiter, serverID, address string) ssh.HostKeyCallback {
			if auth == nil {
				return func(string, net.Addr, ssh.PublicKey) error {
					return domain.NewError(domain.ErrConfig, "host key", fmt.Errorf("host key service is unavailable"))
				}
			}
			return auth.Callback(key, waiter, serverID, address)
		},
	}
	session, err := NewSession(cfg)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	m.sessions[key] = &sessionEntry{session: session, refs: 1}
	m.mu.Unlock()
	session.Start(context.Background())
	return session, nil
}

func (m *Manager) Release(key string) {
	m.mu.Lock()
	entry := m.sessions[key]
	if entry == nil {
		m.mu.Unlock()
		return
	}
	entry.refs--
	if entry.refs > 0 {
		m.mu.Unlock()
		return
	}
	delete(m.sessions, key)
	m.mu.Unlock()
	entry.session.Stop()
}

func (m *Manager) Session(key string) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	entry := m.sessions[key]
	if entry == nil {
		return nil, false
	}
	return entry.session, true
}

func (m *Manager) Statuses() map[string]Status {
	m.mu.Lock()
	sessions := make(map[string]*Session, len(m.sessions))
	for key, entry := range m.sessions {
		sessions[key] = entry.session
	}
	m.mu.Unlock()
	out := make(map[string]Status, len(sessions))
	for key, session := range sessions {
		out[key] = session.Status()
	}
	return out
}

// RetryTor wakes sessions that were waiting for the component to be installed.
func (m *Manager) RetryTor() {
	m.mu.Lock()
	sessions := make([]*Session, 0, len(m.sessions))
	for _, entry := range m.sessions {
		sessions = append(sessions, entry.session)
	}
	m.mu.Unlock()
	for _, session := range sessions {
		status := session.Status()
		if status.State != string(StateFailed) {
			continue
		}
		for _, hop := range status.Hops {
			if hop.Kind == HopTor && hop.State == string(HopFailed) {
				session.Retry()
				break
			}
		}
	}
}

func (m *Manager) CloseAll() {
	m.mu.Lock()
	entries := make([]*sessionEntry, 0, len(m.sessions))
	for key, entry := range m.sessions {
		entries = append(entries, entry)
		delete(m.sessions, key)
	}
	m.disabledServers = map[string]bool{}
	m.mu.Unlock()
	for _, entry := range entries {
		entry.session.Stop()
	}
}

type Reference struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

func (m *Manager) ServerReferences(serverID string) []Reference {
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()
	var out []Reference
	for _, route := range snapshot.Routes {
		for _, hop := range route.Hops {
			if hop.Kind == HopServer && hop.ID == serverID {
				out = append(out, Reference{Kind: "route", ID: route.ID, Name: route.Name})
			}
		}
	}
	for _, rule := range snapshot.ForwardRules {
		if rule.ServerID == serverID {
			out = append(out, Reference{Kind: "forward", ID: rule.ID, Name: rule.Name})
		}
	}
	return out
}

func (m *Manager) ProxyReferences(proxyID string) []Reference {
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()
	var out []Reference
	for _, route := range snapshot.Routes {
		for _, hop := range route.Hops {
			if hop.Kind == HopProxy && hop.ID == proxyID {
				out = append(out, Reference{Kind: "route", ID: route.ID, Name: route.Name})
			}
		}
	}
	return out
}

func (m *Manager) RouteReferences(routeID string) []Reference {
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()
	var out []Reference
	for _, browser := range snapshot.Browsers {
		if browser.RouteID == routeID {
			out = append(out, Reference{Kind: "browser", ID: browser.ID, Name: browser.Name})
		}
	}
	for _, server := range snapshot.Servers {
		if server.UpstreamRouteID == routeID {
			out = append(out, Reference{Kind: "server-upstream", ID: server.ID, Name: server.Name})
		}
	}
	for _, proxy := range snapshot.Proxies {
		if proxy.UpstreamRouteID == routeID {
			out = append(out, Reference{Kind: "proxy-upstream", ID: proxy.ID, Name: proxy.Name})
		}
	}
	return out
}

func (m *Manager) CanDeleteServer(serverID string) (bool, []Reference) {
	refs := m.ServerReferences(serverID)
	return len(refs) == 0, refs
}

func (m *Manager) CanDeleteProxy(proxyID string) (bool, []Reference) {
	refs := m.ProxyReferences(proxyID)
	return len(refs) == 0, refs
}

func (m *Manager) CanDeleteRoute(routeID string) (bool, []Reference) {
	refs := m.RouteReferences(routeID)
	return len(refs) == 0, refs
}

func (m *Manager) Validate() []ValidationIssue {
	m.mu.Lock()
	snapshot := m.snapshot
	m.mu.Unlock()

	issues := ValidateReferenceGraphWithRoutes(snapshot.Routes, snapshot)
	for _, server := range snapshot.Servers {
		if err := server.ValidateShape(); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, EntityID: server.ID,
				Message: fmt.Sprintf("server %s: %v", server.ID, err),
			})
		}
	}
	for _, proxy := range snapshot.Proxies {
		if err := proxy.ValidateShape(); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, EntityID: proxy.ID,
				Message: fmt.Sprintf("proxy %s: %v", proxy.ID, err),
			})
		}
	}
	for _, route := range snapshot.Routes {
		if err := route.ValidateShape(); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, RouteID: route.ID,
				Message: fmt.Sprintf("route %s: %v", route.ID, err),
			})
			continue
		}
		if _, _, err := ExpandRoute(route, snapshot); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, RouteID: route.ID,
				Message: fmt.Sprintf("route %s: %v", route.ID, err),
			})
		}
	}
	for _, rule := range snapshot.ForwardRules {
		if err := rule.ValidateShape(); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, EntityID: rule.ID,
				Message: fmt.Sprintf("forward %s: %v", rule.ID, err),
			})
			continue
		}
		if _, ok := snapshot.Server(rule.ServerID); !ok {
			issues = append(issues, ValidationIssue{
				Kind: IssueMissingEntity, EntityID: rule.ServerID,
				Message: fmt.Sprintf("forward %s references missing server %s", rule.ID, rule.ServerID),
			})
		}
	}
	for _, browser := range snapshot.Browsers {
		if err := browser.ValidateShape(); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, EntityID: browser.ID,
				Message: fmt.Sprintf("browser %s: %v", browser.ID, err),
			})
			continue
		}
		if browser.RouteID == "" {
			continue
		}
		if _, ok := snapshot.Route(browser.RouteID); !ok {
			issues = append(issues, ValidationIssue{
				Kind: IssueMissingRoute, EntityID: browser.ID,
				Message: fmt.Sprintf("browser %s references missing route %s", browser.ID, browser.RouteID),
			})
			continue
		}
		if _, _, err := ExpandRouteID(browser.RouteID, snapshot); err != nil {
			issues = append(issues, ValidationIssue{
				Kind: IssueInvalidEntity, EntityID: browser.ID,
				Message: fmt.Sprintf("browser %s: %v", browser.ID, err),
			})
		}
	}
	return issues
}
