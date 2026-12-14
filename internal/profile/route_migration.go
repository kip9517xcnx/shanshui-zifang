package profile

import (
	"fmt"
	"net"
	"os"
	"strconv"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

const routeSchemaVersion = 1

// RouteMigrationReport summarizes a legacy Tunnel -> Route entity migration.
// It is safe to log: it never contains secrets.
type RouteMigrationReport struct {
	Migrated bool     `json:"migrated"`
	Profiles int      `json:"profiles"`
	Servers  int      `json:"servers"`
	Proxies  int      `json:"proxies"`
	Routes   int      `json:"routes"`
	Forwards int      `json:"forwards"`
	Browsers int      `json:"browsers"`
	Warnings []string `json:"warnings,omitempty"`
}

// MigrateRoutes converts legacy tunnels into Server/Proxy/Route/ForwardRule/
// Browser entities and persists the result. It is idempotent and never
// overwrites an existing entity with the same deterministic ID.
func (s *Store) MigrateRoutes() (RouteMigrationReport, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.RouteSchema >= routeSchemaVersion {
		return RouteMigrationReport{}, nil
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return RouteMigrationReport{}, err
	}
	if err = preserveSnapshot(s.path+".pre-route.bak", raw); err != nil {
		return RouteMigrationReport{}, err
	}
	next := cloneState(s.state)
	report := migrateRoutes(&next)
	next.RouteSchema = routeSchemaVersion
	if err := s.persistStateLocked(next); err != nil {
		return report, err
	}
	s.state = next
	return report, nil
}

func migrateRoutes(st *State) RouteMigrationReport {
	m := &routeMigrator{
		st:           st,
		serverIndex:  map[string]int{},
		proxyIndex:   map[string]int{},
		routeIndex:   map[string]int{},
		browserIndex: map[string]int{},
		forwardIndex: map[string]int{},
	}
	m.indexExisting()

	profileIDs := make(map[string]bool, len(st.Profiles))
	entryRoutes := make(map[string]string, len(st.Profiles))
	for _, p := range st.Profiles {
		profileIDs[p.ID] = true
	}

	for _, p := range st.Profiles {
		m.report.Profiles++
		serverID := "srv-" + p.ID
		m.ensureServer(route.Server{
			ID: serverID, Name: p.Name, Host: p.Host, Port: p.Port, User: p.User,
			AuthType: p.AuthType, Password: p.Password, KeyPath: p.KeyPath,
			KeyPassphrase: p.KeyPassphrase, LegacyTunnelID: p.ID,
		})

		var entryHops []route.RouteHop
		for i, hop := range p.Chain {
			switch hop.Type {
			case "", "direct":
				continue
			case "tunnel":
				if hop.TunnelID == "" {
					m.warn("profile %s chain hop %d: empty tunnel id skipped", p.ID, i)
					continue
				}
				if hop.TunnelID == p.ID {
					m.warn("profile %s chain hop %d: self reference skipped", p.ID, i)
					continue
				}
				if !profileIDs[hop.TunnelID] {
					m.warn("profile %s chain hop %d references missing tunnel %s", p.ID, i, hop.TunnelID)
				}
				entryHops = append(entryHops, route.RouteHop{Kind: route.HopServer, ID: "srv-" + hop.TunnelID})
			case "socks5":
				proxyID := fmt.Sprintf("pxy-%s-%d", p.ID, i)
				name := net.JoinHostPort(hop.Host, strconv.Itoa(hop.Port))
				if name == ":" {
					name = "SOCKS5"
				}
				m.ensureProxy(route.Proxy{
					ID: proxyID, Name: name, Type: route.ProxyTypeSOCKS5,
					Host: hop.Host, Port: hop.Port,
					Username: hop.Username, Password: hop.Password,
				})
				entryHops = append(entryHops, route.RouteHop{Kind: route.HopProxy, ID: proxyID})
			default:
				m.warn("profile %s chain hop %d: unknown type %q skipped", p.ID, i, hop.Type)
			}
		}
		if len(entryHops) > 0 {
			entryID := "rte-" + p.ID + "-entry"
			m.ensureRoute(route.Route{ID: entryID, Name: p.Name + " 入口链", Hops: entryHops, LegacyTunnelID: p.ID})
			entryRoutes[p.ID] = entryID
		} else if len(p.Chain) > 0 {
			m.warn("profile %s chain has no usable hops; no entry route created", p.ID)
		}

		browserRouteID := "rte-" + p.ID + "-browser"
		m.ensureRoute(route.Route{
			ID: browserRouteID, Name: p.Name + " 浏览器链路",
			Hops: []route.RouteHop{{Kind: route.HopServer, ID: serverID}}, LegacyTunnelID: p.ID,
		})
		m.ensureBrowser(route.Browser{ID: p.ID, Name: p.Name, RouteID: browserRouteID, LegacyTunnelID: p.ID})
		if i, ok := m.browserIndex[p.ID]; ok && st.Browsers[i].RouteID == "" {
			st.Browsers[i].RouteID = browserRouteID
		}

		for j, f := range p.Forwards {
			id := fmt.Sprintf("fwd-%s-%d", p.ID, j)
			m.ensureForward(route.ForwardRule{
				ID: id, Name: fmt.Sprintf("127.0.0.1:%d → %s:%d", f.LocalPort, f.RemoteHost, f.RemotePort),
				ServerID: serverID, LocalPort: f.LocalPort, RemoteHost: f.RemoteHost, RemotePort: f.RemotePort,
				AutoStart: p.AutoConnectOnNextStart, LegacyTunnelID: p.ID,
			})
		}
	}

	for id, entryRouteID := range entryRoutes {
		if i, ok := m.serverIndex["srv-"+id]; ok && st.Servers[i].UpstreamRouteID == "" {
			st.Servers[i].UpstreamRouteID = entryRouteID
		}
	}

	for i := range st.Sites {
		site := &st.Sites[i]
		if site.BrowserID != "" {
			if _, ok := m.browserIndex[site.BrowserID]; !ok {
				m.ensureBrowser(route.Browser{ID: site.BrowserID, Name: "未迁移浏览器 " + site.BrowserID})
				m.warn("site %s references missing browser %s; placeholder created", site.ID, site.BrowserID)
			}
			continue
		}
		if site.TunnelID == "" {
			m.ensureLocalBrowser()
			site.BrowserID = route.LocalBrowserID
			continue
		}
		if profileIDs[site.TunnelID] {
			site.BrowserID = site.TunnelID
			continue
		}
		m.ensureBrowser(route.Browser{ID: site.TunnelID, Name: "未迁移浏览器 " + site.TunnelID})
		site.BrowserID = site.TunnelID
		m.warn("site %s references missing tunnel %s; placeholder browser created", site.ID, site.TunnelID)
	}

	for _, sp := range st.SavedProxies {
		m.ensureProxy(route.Proxy{
			ID: "pxy-saved-" + sp.ID, Name: sp.Name, Type: route.ProxyTypeSOCKS5,
			Host: sp.Host, Port: sp.Port, Username: sp.Username, Password: sp.Password,
			LegacySavedID: sp.ID,
		})
	}

	if hosts, ok := st.TunnelWhitelists[""]; ok {
		m.ensureLocalBrowser()
		if _, exists := st.TunnelWhitelists[route.LocalBrowserID]; !exists {
			st.TunnelWhitelists[route.LocalBrowserID] = append([]string(nil), hosts...)
		}
		delete(st.TunnelWhitelists, "")
	}
	if placement, ok := st.TunnelWindows[""]; ok {
		m.ensureLocalBrowser()
		if _, exists := st.TunnelWindows[route.LocalBrowserID]; !exists {
			st.TunnelWindows[route.LocalBrowserID] = placement
		}
		delete(st.TunnelWindows, "")
	}

	m.report.Migrated = true
	return m.report
}

type routeMigrator struct {
	st           *State
	report       RouteMigrationReport
	serverIndex  map[string]int
	proxyIndex   map[string]int
	routeIndex   map[string]int
	browserIndex map[string]int
	forwardIndex map[string]int
}

func (m *routeMigrator) indexExisting() {
	for i, server := range m.st.Servers {
		m.serverIndex[server.ID] = i
	}
	for i, proxy := range m.st.Proxies {
		m.proxyIndex[proxy.ID] = i
	}
	for i, r := range m.st.Routes {
		m.routeIndex[r.ID] = i
	}
	for i, browser := range m.st.Browsers {
		m.browserIndex[browser.ID] = i
	}
	for i, rule := range m.st.ForwardRules {
		m.forwardIndex[rule.ID] = i
	}
}

func (m *routeMigrator) warn(format string, args ...any) {
	m.report.Warnings = append(m.report.Warnings, fmt.Sprintf(format, args...))
}

func (m *routeMigrator) ensureServer(server route.Server) {
	if _, ok := m.serverIndex[server.ID]; ok {
		return
	}
	m.serverIndex[server.ID] = len(m.st.Servers)
	m.st.Servers = append(m.st.Servers, server)
	m.report.Servers++
}

func (m *routeMigrator) ensureProxy(proxy route.Proxy) {
	if _, ok := m.proxyIndex[proxy.ID]; ok {
		return
	}
	m.proxyIndex[proxy.ID] = len(m.st.Proxies)
	m.st.Proxies = append(m.st.Proxies, proxy)
	m.report.Proxies++
}

func (m *routeMigrator) ensureRoute(r route.Route) {
	if _, ok := m.routeIndex[r.ID]; ok {
		return
	}
	r.Hops = append([]route.RouteHop(nil), r.Hops...)
	m.routeIndex[r.ID] = len(m.st.Routes)
	m.st.Routes = append(m.st.Routes, r)
	m.report.Routes++
}

func (m *routeMigrator) ensureBrowser(browser route.Browser) {
	if _, ok := m.browserIndex[browser.ID]; ok {
		return
	}
	m.browserIndex[browser.ID] = len(m.st.Browsers)
	m.st.Browsers = append(m.st.Browsers, browser)
	m.report.Browsers++
}

func (m *routeMigrator) ensureForward(rule route.ForwardRule) {
	if _, ok := m.forwardIndex[rule.ID]; ok {
		return
	}
	m.forwardIndex[rule.ID] = len(m.st.ForwardRules)
	m.st.ForwardRules = append(m.st.ForwardRules, rule)
	m.report.Forwards++
}

func (m *routeMigrator) ensureLocalBrowser() {
	m.ensureBrowser(route.Browser{ID: route.LocalBrowserID, Name: "本地浏览器"})
}
