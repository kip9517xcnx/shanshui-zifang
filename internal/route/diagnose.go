package route

import (
	"context"
	"fmt"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
)

type HopResult struct {
	Step           int    `json:"step"`
	Kind           string `json:"kind"`
	EntityID       string `json:"entityId"`
	Name           string `json:"name"`
	Address        string `json:"address,omitempty"`
	OriginRouteID  string `json:"originRouteId,omitempty"`
	Depth          int    `json:"depth,omitempty"`
	Inserted       bool   `json:"inserted,omitempty"`
	OK             bool   `json:"ok"`
	Error          string `json:"error,omitempty"`
	DurationMS     int64  `json:"durationMs"`
	ExitUnverified bool   `json:"exitUnverified,omitempty"`
}

func (m *Manager) TestRoute(routeID string) ([]HopResult, error) {
	m.mu.Lock()
	snapshot := m.snapshot
	auth := m.auth
	keepAlive, startTor := m.keepAlive, m.startTor
	m.mu.Unlock()
	hops, _, err := ExpandRouteID(routeID, snapshot)
	if err != nil {
		return nil, err
	}
	return probeExpanded("diagnose:"+routeID, hops, auth, keepAlive, startTor)
}

func (m *Manager) TestServer(serverID string) ([]HopResult, error) {
	m.mu.Lock()
	snapshot := m.snapshot
	auth := m.auth
	keepAlive, startTor := m.keepAlive, m.startTor
	m.mu.Unlock()
	hops, _, err := ExpandServer(serverID, snapshot)
	if err != nil {
		return nil, err
	}
	return probeExpanded("diagnose:server:"+serverID, hops, auth, keepAlive, startTor)
}

// TestServerDraft uses the saved entry route with the form's SSH parameters.
func (m *Manager) TestServerDraft(draft Server) ([]HopResult, error) {
	m.mu.Lock()
	snapshot := m.snapshot
	auth := m.auth
	keepAlive, startTor := m.keepAlive, m.startTor
	m.mu.Unlock()
	hops, _, err := ExpandServerDraft(draft, snapshot)
	if err != nil {
		return nil, err
	}
	return probeExpanded("diagnose:server:"+draft.ID, hops, auth, keepAlive, startTor)
}

func (m *Manager) TestProxy(proxyID string) ([]HopResult, error) {
	m.mu.Lock()
	snapshot := m.snapshot
	auth := m.auth
	keepAlive, startTor := m.keepAlive, m.startTor
	m.mu.Unlock()
	hops, _, err := ExpandRoute(Route{
		ID:   "runtime:proxy:" + proxyID,
		Hops: []RouteHop{{Kind: HopProxy, ID: proxyID}},
	}, snapshot)
	if err != nil {
		return nil, err
	}
	return probeExpanded("diagnose:proxy:"+proxyID, hops, auth, keepAlive, startTor)
}

func probeExpanded(waiterID string, hops []ExpandedHop, auth *sshauth.Service, keepAlive time.Duration, startTor TorStarter) ([]HopResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	var base chain.Dialer = chain.Direct{}
	var proxyTimeout time.Duration

	results := make([]HopResult, 0, len(hops))
	for _, hop := range hops {
		start := time.Now()
		result := HopResult{
			Step: hop.Index + 1, Kind: hop.Kind, EntityID: hop.ID, Name: hop.Name,
			Address: hop.Address, OriginRouteID: hop.OriginRouteID,
			Depth: hop.Depth, Inserted: hop.Inserted,
		}
		switch hop.Kind {
		case HopTor:
			var client TorClient
			var err error
			if startTor == nil {
				err = fmt.Errorf("请先准备 Tor 网络组件")
			} else {
				client, err = startTor(ctx, fmt.Sprintf("%s/%d", waiterID, hop.Index), base, true, nil)
			}
			if err != nil {
				result.Error = err.Error()
				result.DurationMS = time.Since(start).Milliseconds()
				return append(results, result), err
			}
			defer client.Close()
			base = client
			proxyTimeout = chain.TorSOCKSHandshakeTimeout
		case HopServer:
			if auth == nil {
				err := domain.NewError(domain.ErrConfig, "route diagnose", fmt.Errorf("host key service is unavailable"))
				result.Error = err.Error()
				result.DurationMS = time.Since(start).Milliseconds()
				results = append(results, result)
				return results, err
			}
			serverAuth, err := serverAuth(hop.Server)
			if err != nil {
				result.Error = err.Error()
				result.DurationMS = time.Since(start).Milliseconds()
				results = append(results, result)
				return results, err
			}
			client, err := sshclient.Connect(ctx, sshclient.Config{
				Target: domain.SSHTarget{
					Host: hop.Server.Host, Port: hop.Server.Port, User: hop.Server.User,
				},
				Auth:            serverAuth,
				HostKeyCallback: auth.Callback(waiterID, nil, hop.Server.ID, hop.Address),
				Dialer:          base,
				KeepAlive:       keepAlive,
			})
			if err != nil {
				result.Error = err.Error()
				result.DurationMS = time.Since(start).Milliseconds()
				results = append(results, result)
				return results, err
			}
			defer client.Close()
			base = &sshclient.ClientDialer{Client: client}
		case HopProxy:
			proxy := &chain.SOCKS5{
				Base: base, ProxyAddr: hop.Address, HandshakeTimeout: proxyTimeout,
				Username: hop.Proxy.Username, Password: hop.Proxy.Password,
			}
			if err := proxy.Probe(ctx); err != nil {
				result.Error = err.Error()
				result.DurationMS = time.Since(start).Milliseconds()
				results = append(results, result)
				return results, err
			}
			base = proxy
			result.ExitUnverified = hop.Index == len(hops)-1
		default:
			err := domain.NewError(domain.ErrConfig, "route diagnose", fmt.Errorf("invalid hop kind %q", hop.Kind))
			result.Error = err.Error()
			result.DurationMS = time.Since(start).Milliseconds()
			results = append(results, result)
			return results, err
		}
		result.OK = true
		result.DurationMS = time.Since(start).Milliseconds()
		results = append(results, result)
	}
	return results, nil
}
