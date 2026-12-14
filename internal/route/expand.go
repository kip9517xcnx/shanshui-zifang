package route

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

// Resolver supplies the entity snapshot used by expansion and validation.
// Implementations must return copies, not shared mutable state.
type Resolver interface {
	Route(id string) (Route, bool)
	Server(id string) (Server, bool)
	Proxy(id string) (Proxy, bool)
}

// MapResolver is a simple in-memory Resolver for tests, migration previews and
// diagnostics drafts.
type MapResolver struct {
	Routes  map[string]Route
	Servers map[string]Server
	Proxies map[string]Proxy
}

func (m MapResolver) Route(id string) (Route, bool) {
	r, ok := m.Routes[id]
	return r, ok
}

func (m MapResolver) Server(id string) (Server, bool) {
	s, ok := m.Servers[id]
	return s, ok
}

func (m MapResolver) Proxy(id string) (Proxy, bool) {
	p, ok := m.Proxies[id]
	return p, ok
}

type ExpandedHop struct {
	Kind          string
	ID            string
	Name          string
	Address       string
	OriginRouteID string
	Depth         int
	Inserted      bool
	Index         int
	Server        Server
	Proxy         Proxy
}

type Warning struct {
	Kind     string
	RouteID  string
	HopIndex int
	EntityID string
	Message  string
}

const (
	WarnIgnoredEntry = "ignored-entry"
	WarnDuplicate    = "duplicate-node"
)

type ExpandError struct {
	Kind     string
	HopKind  string
	RouteID  string
	HopIndex int
	EntityID string
	Limit    int
	Path     []string
	Message  string
}

const (
	ExpandMissingRoute  = "missing-route"
	ExpandMissingEntity = "missing-entity"
	ExpandEmptyRoute    = "empty-route"
	ExpandInvalidKind   = "invalid-kind"
	ExpandCycle         = "cycle"
	ExpandTooDeep       = "too-deep"
)

func (e *ExpandError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	switch e.Kind {
	case ExpandCycle:
		return fmt.Sprintf("route cycle: %s", strings.Join(e.Path, " -> "))
	case ExpandMissingRoute:
		return fmt.Sprintf("route %q not found", e.RouteID)
	case ExpandMissingEntity:
		return fmt.Sprintf("route %q hop %d references missing %s %q", e.RouteID, e.HopIndex, e.HopKind, e.EntityID)
	case ExpandEmptyRoute:
		return fmt.Sprintf("route %q is empty", e.RouteID)
	case ExpandInvalidKind:
		return fmt.Sprintf("route %q hop %d has invalid kind %q", e.RouteID, e.HopIndex, e.HopKind)
	case ExpandTooDeep:
		return fmt.Sprintf("expanded route exceeds %d hops", e.Limit)
	default:
		return "route expansion failed"
	}
}

// ExpandRoute expands a Route. Only the first hop of each walked Route expands
// its own UpstreamRouteID. Intermediate hops with an upstream produce a
// warning but are not expanded, because the previous hop is the path to them.
func ExpandRoute(r Route, resolver Resolver) ([]ExpandedHop, []Warning, error) {
	if resolver == nil {
		return nil, nil, fmt.Errorf("route resolver is nil")
	}
	if len(r.Hops) == 0 {
		return nil, nil, &ExpandError{Kind: ExpandEmptyRoute, RouteID: r.ID}
	}

	var out []ExpandedHop
	var warnings []Warning
	stack := make([]string, 0, 4)

	var walk func(cur Route, depth int) error
	walk = func(cur Route, depth int) error {
		for _, id := range stack {
			if id == cur.ID {
				return &ExpandError{Kind: ExpandCycle, RouteID: cur.ID, Path: append(append([]string(nil), stack...), cur.ID)}
			}
		}
		stack = append(stack, cur.ID)
		defer func() { stack = stack[:len(stack)-1] }()

		for i, hop := range cur.Hops {
			var (
				upstream   string
				name       string
				address    string
				serverCopy Server
				proxyCopy  Proxy
			)
			switch hop.Kind {
			case HopTor:
				if !hop.validKind() {
					return &ExpandError{Kind: ExpandMissingEntity, HopKind: hop.Kind, RouteID: cur.ID, HopIndex: i, EntityID: hop.ID}
				}
				name = "Tor 网络"
			case HopServer:
				server, ok := resolver.Server(hop.ID)
				if !ok {
					return &ExpandError{Kind: ExpandMissingEntity, HopKind: hop.Kind, RouteID: cur.ID, HopIndex: i, EntityID: hop.ID}
				}
				serverCopy = server
				upstream = server.UpstreamRouteID
				name = server.Name
				address = net.JoinHostPort(server.Host, strconv.Itoa(server.Port))
			case HopProxy:
				proxy, ok := resolver.Proxy(hop.ID)
				if !ok {
					return &ExpandError{Kind: ExpandMissingEntity, HopKind: hop.Kind, RouteID: cur.ID, HopIndex: i, EntityID: hop.ID}
				}
				proxyCopy = proxy
				upstream = proxy.UpstreamRouteID
				name = proxy.Name
				address = net.JoinHostPort(proxy.Host, strconv.Itoa(proxy.Port))
			default:
				return &ExpandError{Kind: ExpandInvalidKind, HopKind: hop.Kind, RouteID: cur.ID, HopIndex: i, EntityID: hop.ID}
			}
			if name == "" {
				name = hop.ID
			}

			if i == 0 && upstream != "" {
				up, ok := resolver.Route(upstream)
				if !ok {
					return &ExpandError{Kind: ExpandMissingRoute, RouteID: upstream, HopIndex: i, EntityID: hop.ID}
				}
				if err := walk(up, depth+1); err != nil {
					return err
				}
			}
			if i > 0 && upstream != "" {
				warnings = append(warnings, Warning{
					Kind: WarnIgnoredEntry, RouteID: cur.ID, HopIndex: i, EntityID: hop.ID,
					Message: "该节点的入口链在本链路中未使用；如需使用，请把入口链节点显式加入链路。",
				})
			}

			out = append(out, ExpandedHop{
				Kind: hop.Kind, ID: hop.ID, Name: name, Address: address,
				OriginRouteID: cur.ID, Depth: depth, Inserted: depth > 0,
				Index: len(out), Server: serverCopy, Proxy: proxyCopy,
			})
			if len(out) > MaxExpandedHops {
				return &ExpandError{Kind: ExpandTooDeep, Limit: MaxExpandedHops, Path: append([]string(nil), stack...)}
			}
		}
		return nil
	}

	if err := walk(r, 0); err != nil {
		return nil, warnings, err
	}
	seen := make(map[string]int, len(out))
	for _, hop := range out {
		key := hop.Kind + ":" + hop.ID
		if first, ok := seen[key]; ok {
			warnings = append(warnings, Warning{
				Kind: WarnDuplicate, RouteID: hop.OriginRouteID, HopIndex: hop.Index, EntityID: hop.ID,
				Message: fmt.Sprintf("节点 %s 在链路中重复出现（第 %d 和第 %d 跳），会产生多段连接。", hop.Name, first+1, hop.Index+1),
			})
			continue
		}
		seen[key] = hop.Index
	}
	return out, warnings, nil
}

func ExpandRouteID(routeID string, resolver Resolver) ([]ExpandedHop, []Warning, error) {
	r, ok := resolver.Route(routeID)
	if !ok {
		return nil, nil, &ExpandError{Kind: ExpandMissingRoute, RouteID: routeID}
	}
	return ExpandRoute(r, resolver)
}

// ExpandServer expands the synthetic [Server] route used by ForwardGroup and
// Server diagnostics. The server's own UpstreamRouteID is honored because it
// is the first hop.
func ExpandServer(serverID string, resolver Resolver) ([]ExpandedHop, []Warning, error) {
	server, ok := resolver.Server(serverID)
	if !ok {
		return nil, nil, &ExpandError{Kind: ExpandMissingEntity, RouteID: "runtime:server:" + serverID, EntityID: serverID}
	}
	return ExpandRoute(Route{
		ID:   "runtime:server:" + serverID,
		Name: "Server " + server.Name,
		Hops: []RouteHop{{Kind: HopServer, ID: serverID}},
	}, resolver)
}

type serverDraftResolver struct {
	Resolver
	draft Server
}

func (r serverDraftResolver) Server(id string) (Server, bool) {
	if id == r.draft.ID {
		return r.draft, true
	}
	return r.Resolver.Server(id)
}

func ExpandServerDraft(draft Server, resolver Resolver) ([]ExpandedHop, []Warning, error) {
	return ExpandServer(draft.ID, serverDraftResolver{Resolver: resolver, draft: draft})
}

type ValidationIssue struct {
	Kind     string
	RouteID  string
	HopIndex int
	EntityID string
	Message  string
}

const (
	IssueMissingRoute  = "missing-route"
	IssueMissingEntity = "missing-entity"
	IssueInvalidKind   = "invalid-kind"
	IssueInvalidEntity = "invalid-entity"
	IssueEmptyRoute    = "empty-route"
	IssueCycle         = "cycle"
)

// ValidateReferenceGraph checks every reference, including UpstreamRouteID of
// intermediate hops that expansion deliberately ignores. This catches dormant
// cycles and dangling references before they become runtime surprises.
func ValidateReferenceGraph(resolver Resolver) []ValidationIssue {
	if resolver == nil {
		return []ValidationIssue{{Kind: IssueMissingEntity, Message: "route resolver is nil"}}
	}
	enumerator, ok := resolver.(interface{ AllRoutes() []Route })
	if !ok {
		return []ValidationIssue{{Kind: IssueMissingEntity, Message: "resolver cannot enumerate routes"}}
	}
	return ValidateReferenceGraphWithRoutes(enumerator.AllRoutes(), resolver)
}

// ValidateReferenceGraphWithRoutes is the explicit enumeration form used by
// managers that already have a route list.
func ValidateReferenceGraphWithRoutes(routes []Route, resolver Resolver) []ValidationIssue {
	if resolver == nil {
		return []ValidationIssue{{Kind: IssueMissingEntity, Message: "route resolver is nil"}}
	}
	checker := &refChecker{
		resolver: resolver,
		visiting: map[string]bool{},
		visited:  map[string]bool{},
	}
	for _, route := range routes {
		checker.checkRoute(route)
	}
	return checker.issues
}

type refChecker struct {
	resolver Resolver
	issues   []ValidationIssue
	visiting map[string]bool
	visited  map[string]bool
	stack    []string
}

func (c *refChecker) checkRoute(route Route) bool {
	token := "route:" + route.ID
	if c.visiting[token] {
		c.issueCycle(token, route.ID, "")
		return false
	}
	if c.visited[token] {
		return true
	}
	c.visiting[token] = true
	c.stack = append(c.stack, token)
	ok := true
	if len(route.Hops) == 0 {
		c.issues = append(c.issues, ValidationIssue{
			Kind: IssueEmptyRoute, RouteID: route.ID,
			Message: fmt.Sprintf("route %q is empty", route.ID),
		})
		ok = false
	}
	for i, hop := range route.Hops {
		if !hop.validKind() {
			c.issues = append(c.issues, ValidationIssue{
				Kind: IssueInvalidKind, RouteID: route.ID, HopIndex: i, EntityID: hop.ID,
				Message: fmt.Sprintf("route %q hop %d has invalid kind %q", route.ID, i, hop.Kind),
			})
			ok = false
			continue
		}
		if !c.checkEntity(hop.Kind, hop.ID) {
			ok = false
		}
	}
	c.stack = c.stack[:len(c.stack)-1]
	delete(c.visiting, token)
	c.visited[token] = true
	return ok
}

func (c *refChecker) checkEntity(kind, id string) bool {
	token := kind + ":" + id
	if c.visiting[token] {
		c.issueCycle(token, "", id)
		return false
	}
	if c.visited[token] {
		return true
	}
	c.visiting[token] = true
	c.stack = append(c.stack, token)
	ok := true
	var upstream string
	switch kind {
	case HopServer:
		server, exists := c.resolver.Server(id)
		if !exists {
			c.issues = append(c.issues, ValidationIssue{Kind: IssueMissingEntity, EntityID: id, Message: "server " + id + " not found"})
			ok = false
		} else {
			upstream = server.UpstreamRouteID
		}
	case HopProxy:
		proxy, exists := c.resolver.Proxy(id)
		if !exists {
			c.issues = append(c.issues, ValidationIssue{Kind: IssueMissingEntity, EntityID: id, Message: "proxy " + id + " not found"})
			ok = false
		} else {
			upstream = proxy.UpstreamRouteID
		}
	}
	if upstream != "" {
		up, exists := c.resolver.Route(upstream)
		if !exists {
			c.issues = append(c.issues, ValidationIssue{
				Kind: IssueMissingRoute, EntityID: id,
				Message: fmt.Sprintf("%s %s references missing route %s", kind, id, upstream),
			})
			ok = false
		} else if !c.checkRoute(up) {
			ok = false
		}
	}
	c.stack = c.stack[:len(c.stack)-1]
	delete(c.visiting, token)
	c.visited[token] = true
	return ok
}

func (c *refChecker) issueCycle(token, routeID, entityID string) {
	path := append(append([]string(nil), c.stack...), token)
	c.issues = append(c.issues, ValidationIssue{
		Kind: IssueCycle, RouteID: routeID, EntityID: entityID,
		Message: "reference cycle: " + strings.Join(path, " -> "),
	})
}

func (m MapResolver) AllRoutes() []Route {
	out := make([]Route, 0, len(m.Routes))
	for _, route := range m.Routes {
		out = append(out, route)
	}
	return out
}
