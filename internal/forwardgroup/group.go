// Package forwardgroup owns the local forward listeners for one Server. All
// rules bound to the same Server share one Route session (key fwd:<serverID>).
package forwardgroup

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strconv"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/forward"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

type SessionProvider interface {
	AcquireServer(key, serverID string, onStatus func(route.Status)) (*route.Session, error)
	Release(key string)
}

type ForwardStatus struct {
	ID                string `json:"id"`
	Name              string `json:"name,omitempty"`
	ServerID          string `json:"serverId"`
	LocalPort         int    `json:"localPort"`
	RemoteHost        string `json:"remoteHost"`
	RemotePort        int    `json:"remotePort"`
	AutoStart         bool   `json:"autoStart"`
	Running           bool   `json:"running"`
	Error             string `json:"error,omitempty"`
	RouteState        string `json:"routeState,omitempty"`
	RouteError        string `json:"routeError,omitempty"`
	RouteRetryCount   int    `json:"routeRetryCount,omitempty"`
	RouteRetryAt      int64  `json:"routeRetryAt,omitempty"`
	RouteHasConnected bool   `json:"routeHasConnected,omitempty"`
	BytesIn           int64  `json:"bytesIn,omitempty"`
	BytesOut          int64  `json:"bytesOut,omitempty"`
	Origin            string `json:"origin,omitempty"`
}

type runningRule struct {
	rule      route.ForwardRule
	forwarder *forward.Forwarder
	traffic   forward.Traffic
	err       string
	failed    bool
}

type group struct {
	serverID   string
	sessionKey string
	session    *route.Session
	rules      map[string]*runningRule
}

type Manager struct {
	mu       sync.Mutex
	provider SessionProvider
	rules    []route.ForwardRule
	groups   map[string]*group
}

func New(provider SessionProvider) *Manager {
	return &Manager{provider: provider, groups: map[string]*group{}}
}

func (m *Manager) SetProvider(provider SessionProvider) {
	m.mu.Lock()
	m.provider = provider
	m.mu.Unlock()
}

func (m *Manager) Rules() []route.ForwardRule {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]route.ForwardRule(nil), m.rules...)
}

// SetRules replaces the configured rules. Running rules are protected by the
// admin layer (a running rule cannot be edited or deleted), so replacing the
// configuration here must not stop unrelated groups.
func (m *Manager) SetRules(rules []route.ForwardRule) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules = append([]route.ForwardRule(nil), rules...)
	return nil
}

func (m *Manager) Start(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	rule, ok := m.ruleLocked(id)
	if !ok {
		return fmt.Errorf("转发规则不存在")
	}
	g := m.groups[rule.ServerID]
	if g == nil {
		g = &group{serverID: rule.ServerID, sessionKey: "fwd:" + rule.ServerID, rules: map[string]*runningRule{}}
		m.groups[rule.ServerID] = g
	}
	if running := g.rules[id]; running != nil {
		if !running.failed {
			return nil
		}
		delete(g.rules, id)
	}
	if m.portInUseLocked(rule.LocalPort, id) {
		return domain.NewError(domain.ErrPortInUse, "forward local port", fmt.Errorf("本地端口 %d 已被其他转发占用", rule.LocalPort))
	}
	if m.provider == nil {
		return fmt.Errorf("转发会话服务未初始化")
	}
	if g.session == nil {
		session, err := m.provider.AcquireServer(g.sessionKey, rule.ServerID, nil)
		if err != nil {
			if len(g.rules) == 0 {
				delete(m.groups, rule.ServerID)
			}
			return err
		}
		g.session = session
	}
	spec := domain.Forward{
		LocalHost: "127.0.0.1", LocalPort: rule.LocalPort,
		RemoteHost: rule.RemoteHost, RemotePort: rule.RemotePort,
	}
	running := &runningRule{rule: rule}
	forwarder, err := forward.StartWithTraffic(context.Background(), spec, &sessionDialer{session: g.session}, &running.traffic)
	if err != nil {
		if len(g.rules) == 0 {
			m.provider.Release(g.sessionKey)
			delete(m.groups, rule.ServerID)
		}
		return err
	}
	running.forwarder = forwarder
	g.rules[id] = running
	go m.watchForwarder(g.serverID, id, forwarder)
	return nil
}

func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	var (
		g       *group
		running *runningRule
	)
	for _, candidate := range m.groups {
		if rule := candidate.rules[id]; rule != nil {
			g = candidate
			running = rule
			break
		}
	}
	if running == nil {
		m.mu.Unlock()
		return nil
	}
	delete(g.rules, id)
	release := len(g.rules) == 0
	if release {
		delete(m.groups, g.serverID)
	}
	provider := m.provider
	m.mu.Unlock()

	running.forwarder.Close()
	if release && provider != nil {
		provider.Release(g.sessionKey)
	}
	return nil
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	groups := make([]*group, 0, len(m.groups))
	for _, g := range m.groups {
		groups = append(groups, g)
	}
	m.groups = map[string]*group{}
	provider := m.provider
	m.mu.Unlock()
	for _, g := range groups {
		for _, running := range g.rules {
			running.forwarder.Close()
		}
		if provider != nil {
			provider.Release(g.sessionKey)
		}
	}
}

func (m *Manager) AutoStart() []error {
	m.mu.Lock()
	rules := append([]route.ForwardRule(nil), m.rules...)
	m.mu.Unlock()
	var errs []error
	for _, rule := range rules {
		if !rule.AutoStart {
			continue
		}
		if err := m.Start(rule.ID); err != nil {
			errs = append(errs, fmt.Errorf("转发 %s 自动启动失败：%w", rule.ID, err))
		}
	}
	return errs
}

func (m *Manager) Statuses() []ForwardStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ForwardStatus, 0, len(m.rules))
	for _, rule := range m.rules {
		status := ForwardStatus{
			ID: rule.ID, Name: rule.Name, ServerID: rule.ServerID,
			LocalPort: rule.LocalPort, RemoteHost: rule.RemoteHost, RemotePort: rule.RemotePort,
			AutoStart: rule.AutoStart, Origin: fmt.Sprintf("http://127.0.0.1:%d", rule.LocalPort),
		}
		if g := m.groups[rule.ServerID]; g != nil {
			if running := g.rules[rule.ID]; running != nil {
				if g.session != nil {
					routeStatus := g.session.Status()
					status.RouteState = routeStatus.State
					status.RouteError = routeStatus.Error
					status.RouteRetryCount = routeStatus.RetryCount
					status.RouteRetryAt = routeStatus.RetryAt
					status.RouteHasConnected = routeStatus.HasConnected
				}
				status.Running = !running.failed
				status.Error = running.err
				status.BytesIn, status.BytesOut = running.traffic.Snapshot()
				if addr := running.forwarder.Addr(); addr != nil {
					status.Origin = "http://" + addr.String()
				}
			}
		}
		out = append(out, status)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// RunningOrigins returns the loopback HTTP/HTTPS origins of live forwarders
// for one Server. Browsers may navigate only to these exact origins.
func (m *Manager) RunningOrigins(serverID string) []string {
	m.mu.Lock()
	g := m.groups[serverID]
	var ports []int
	if g != nil {
		for _, running := range g.rules {
			if running.forwarder == nil || running.failed {
				continue
			}
			addr := running.forwarder.Addr()
			if addr == nil {
				continue
			}
			_, portText, err := net.SplitHostPort(addr.String())
			if err != nil {
				continue
			}
			port, err := strconv.Atoi(portText)
			if err != nil {
				continue
			}
			ports = append(ports, port)
		}
	}
	m.mu.Unlock()
	seen := map[int]bool{}
	var out []string
	for _, port := range ports {
		if seen[port] {
			continue
		}
		seen[port] = true
		out = append(out, fmt.Sprintf("http://127.0.0.1:%d", port), fmt.Sprintf("https://127.0.0.1:%d", port))
	}
	sort.Strings(out)
	return out
}

func (m *Manager) SessionStatus(serverID string) (route.Status, bool) {
	m.mu.Lock()
	g := m.groups[serverID]
	var session *route.Session
	if g != nil {
		session = g.session
	}
	m.mu.Unlock()
	if session == nil {
		return route.Status{}, false
	}
	return session.Status(), true
}

func (m *Manager) ruleLocked(id string) (route.ForwardRule, bool) {
	for _, rule := range m.rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return route.ForwardRule{}, false
}

func (m *Manager) portInUseLocked(port int, exceptID string) bool {
	for _, g := range m.groups {
		for id, running := range g.rules {
			if id == exceptID || running.failed {
				continue
			}
			if running.rule.LocalPort == port {
				return true
			}
		}
	}
	return false
}

func (m *Manager) watchForwarder(serverID, id string, forwarder *forward.Forwarder) {
	<-forwarder.Done()
	if err := forwarder.Err(); err != nil {
		forwarder.Close()
		m.mu.Lock()
		if g := m.groups[serverID]; g != nil {
			if running := g.rules[id]; running != nil && running.forwarder == forwarder {
				running.err = err.Error()
				running.failed = true
			}
		}
		m.mu.Unlock()
	}
}

type sessionDialer struct {
	session *route.Session
}

func (d *sessionDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d.session == nil {
		return nil, fmt.Errorf("转发链路尚未就绪")
	}
	return d.session.DialContext(ctx, network, address)
}
