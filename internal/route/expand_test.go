package route

import (
	"fmt"
	"strings"
	"testing"
)

func testResolver(servers []Server, proxies []Proxy, routes []Route) MapResolver {
	resolver := MapResolver{
		Servers: map[string]Server{},
		Proxies: map[string]Proxy{},
		Routes:  map[string]Route{},
	}
	for _, server := range servers {
		resolver.Servers[server.ID] = server
	}
	for _, proxy := range proxies {
		resolver.Proxies[proxy.ID] = proxy
	}
	for _, r := range routes {
		resolver.Routes[r.ID] = r
	}
	return resolver
}

func TestExpandSingleServerAndProxy(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Name: "服务器一", Host: "10.0.0.1", Port: 22}},
		[]Proxy{{ID: "p1", Name: "代理一", Type: ProxyTypeSOCKS5, Host: "10.0.0.2", Port: 1080}},
		[]Route{
			{ID: "rs", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}}},
			{ID: "rp", Hops: []RouteHop{{Kind: HopProxy, ID: "p1"}}},
		},
	)
	hops, warnings, err := ExpandRouteID("rs", resolver)
	if err != nil || len(warnings) != 0 || len(hops) != 1 {
		t.Fatalf("server expand: hops=%+v warnings=%+v err=%v", hops, warnings, err)
	}
	if hops[0].Kind != HopServer || hops[0].Name != "服务器一" || hops[0].Address != "10.0.0.1:22" ||
		hops[0].Depth != 0 || hops[0].Inserted || hops[0].Index != 0 {
		t.Fatalf("server hop = %+v", hops[0])
	}
	hops, _, err = ExpandRouteID("rp", resolver)
	if err != nil || len(hops) != 1 || hops[0].Kind != HopProxy || hops[0].Address != "10.0.0.2:1080" {
		t.Fatalf("proxy expand: hops=%+v err=%v", hops, err)
	}
}

func TestExpandFirstHopEntryChain(t *testing.T) {
	resolver := testResolver(
		[]Server{
			{ID: "s1", Name: "入口服务器", Host: "10.0.0.1", Port: 22},
			{ID: "s2", Name: "目标服务器", Host: "10.0.0.2", Port: 22, UpstreamRouteID: "u2"},
		},
		[]Proxy{{ID: "p1", Name: "入口代理", Type: ProxyTypeSOCKS5, Host: "10.0.0.3", Port: 1080}},
		[]Route{
			{ID: "u2", Hops: []RouteHop{{Kind: HopProxy, ID: "p1"}}},
			{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s2"}}},
		},
	)
	hops, warnings, err := ExpandRouteID("r", resolver)
	if err != nil || len(warnings) != 0 {
		t.Fatalf("expand err=%v warnings=%+v", err, warnings)
	}
	if len(hops) != 2 || hops[0].ID != "p1" || hops[1].ID != "s2" {
		t.Fatalf("hops = %+v", hops)
	}
	if !hops[0].Inserted || hops[0].Depth != 1 || hops[0].OriginRouteID != "u2" {
		t.Fatalf("inserted hop = %+v", hops[0])
	}
	if hops[1].Inserted || hops[1].Depth != 0 || hops[1].OriginRouteID != "r" {
		t.Fatalf("outer hop = %+v", hops[1])
	}
}

func TestExpandNestedFirstHopEntries(t *testing.T) {
	resolver := testResolver(
		[]Server{
			{ID: "s2", Name: "二层", Host: "10.0.0.2", Port: 22, UpstreamRouteID: "u2"},
			{ID: "s3", Name: "三层", Host: "10.0.0.3", Port: 22, UpstreamRouteID: "u3"},
		},
		[]Proxy{{ID: "p1", Name: "底层代理", Type: ProxyTypeSOCKS5, Host: "10.0.0.4", Port: 1080}},
		[]Route{
			{ID: "u2", Hops: []RouteHop{{Kind: HopProxy, ID: "p1"}}},
			{ID: "u3", Hops: []RouteHop{{Kind: HopServer, ID: "s2"}}},
			{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s3"}}},
		},
	)
	hops, _, err := ExpandRouteID("r", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if len(hops) != 3 || hops[0].ID != "p1" || hops[1].ID != "s2" || hops[2].ID != "s3" {
		t.Fatalf("hops = %+v", hops)
	}
	if hops[0].Depth != 2 || hops[1].Depth != 1 || hops[2].Depth != 0 {
		t.Fatalf("depths = %d,%d,%d", hops[0].Depth, hops[1].Depth, hops[2].Depth)
	}
}

func TestExpandMiddleHopUpstreamIgnored(t *testing.T) {
	resolver := testResolver(
		[]Server{
			{ID: "s1", Name: "第一跳", Host: "10.0.0.1", Port: 22},
			{ID: "s2", Name: "第二跳", Host: "10.0.0.2", Port: 22, UpstreamRouteID: "u2"},
		},
		[]Proxy{{ID: "p1", Name: "未使用代理", Type: ProxyTypeSOCKS5, Host: "10.0.0.3", Port: 1080}},
		[]Route{
			{ID: "u2", Hops: []RouteHop{{Kind: HopProxy, ID: "p1"}}},
			{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}, {Kind: HopServer, ID: "s2"}}},
		},
	)
	hops, warnings, err := ExpandRouteID("r", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if len(hops) != 2 || hops[0].ID != "s1" || hops[1].ID != "s2" {
		t.Fatalf("hops = %+v", hops)
	}
	if len(warnings) != 1 || warnings[0].Kind != WarnIgnoredEntry || warnings[0].HopIndex != 1 {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestExpandRejectsCycle(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Host: "10.0.0.1", Port: 22, UpstreamRouteID: "r"}},
		nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}}}},
	)
	_, _, err := ExpandRouteID("r", resolver)
	var expandErr *ExpandError
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("cycle error = %v", err)
	}
	if !asExpandError(err, &expandErr) || expandErr.Kind != ExpandCycle {
		t.Fatalf("expand error = %#v", expandErr)
	}
}

func TestValidateReferenceGraphFindsDormantCycle(t *testing.T) {
	resolver := testResolver(
		[]Server{
			{ID: "s1", Host: "10.0.0.1", Port: 22},
			{ID: "s2", Host: "10.0.0.2", Port: 22, UpstreamRouteID: "r"},
		},
		nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}, {Kind: HopServer, ID: "s2"}}}},
	)
	// Expansion itself succeeds because s2 is an intermediate hop.
	if _, _, err := ExpandRouteID("r", resolver); err != nil {
		t.Fatalf("active expansion failed: %v", err)
	}
	issues := ValidateReferenceGraph(resolver)
	if len(issues) != 1 || issues[0].Kind != IssueCycle {
		t.Fatalf("issues = %+v", issues)
	}
}

func TestExpandTooDeep(t *testing.T) {
	const count = 13
	var servers []Server
	var routes []Route
	for i := 0; i < count; i++ {
		id := fmt.Sprintf("s%d", i)
		server := Server{ID: id, Name: id, Host: "10.0.0.1", Port: 2200 + i}
		if i+1 < count {
			upstream := fmt.Sprintf("u%d", i)
			server.UpstreamRouteID = upstream
			routes = append(routes, Route{
				ID:   upstream,
				Hops: []RouteHop{{Kind: HopServer, ID: fmt.Sprintf("s%d", i+1)}},
			})
		}
		servers = append(servers, server)
	}
	routes = append(routes, Route{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s0"}}})
	resolver := testResolver(servers, nil, routes)
	_, _, err := ExpandRouteID("r", resolver)
	var expandErr *ExpandError
	if err == nil || !asExpandError(err, &expandErr) || expandErr.Kind != ExpandTooDeep {
		t.Fatalf("deep error = %v (%#v)", err, expandErr)
	}
}

func TestExpandAllowsLegacyExplicitHops(t *testing.T) {
	var servers []Server
	var hops []RouteHop
	for i := 0; i < 9; i++ {
		id := fmt.Sprintf("s%d", i)
		servers = append(servers, Server{ID: id, Host: "10.0.0.1", Port: 2200 + i})
		hops = append(hops, RouteHop{Kind: HopServer, ID: id})
	}
	resolver := testResolver(servers, nil, []Route{{ID: "r", Hops: hops}})
	expanded, _, err := ExpandRouteID("r", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if len(expanded) != 9 {
		t.Fatalf("expanded = %d", len(expanded))
	}
}

func TestExpandMissingReferences(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Host: "10.0.0.1", Port: 22, UpstreamRouteID: "missing"}},
		nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}}}},
	)
	_, _, err := ExpandRouteID("r", resolver)
	var expandErr *ExpandError
	if err == nil || !asExpandError(err, &expandErr) || expandErr.Kind != ExpandMissingRoute {
		t.Fatalf("missing route error = %v (%#v)", err, expandErr)
	}
	resolver = testResolver(nil, nil, []Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "ghost"}}}})
	_, _, err = ExpandRouteID("r", resolver)
	if err == nil || !asExpandError(err, &expandErr) || expandErr.Kind != ExpandMissingEntity {
		t.Fatalf("missing entity error = %v (%#v)", err, expandErr)
	}
}

func TestExpandDuplicateWarning(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Name: "重复", Host: "10.0.0.1", Port: 22}},
		nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}, {Kind: HopServer, ID: "s1"}}}},
	)
	hops, warnings, err := ExpandRouteID("r", resolver)
	if err != nil || len(hops) != 2 {
		t.Fatalf("hops=%+v err=%v", hops, err)
	}
	if len(warnings) != 1 || warnings[0].Kind != WarnDuplicate {
		t.Fatalf("warnings = %+v", warnings)
	}
}

func TestExpandServerHonorsUpstream(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Name: "目标", Host: "10.0.0.1", Port: 22, UpstreamRouteID: "u"}},
		[]Proxy{{ID: "p1", Name: "入口", Type: ProxyTypeSOCKS5, Host: "10.0.0.2", Port: 1080}},
		[]Route{{ID: "u", Hops: []RouteHop{{Kind: HopProxy, ID: "p1"}}}},
	)
	hops, _, err := ExpandServer("s1", resolver)
	if err != nil || len(hops) != 2 || hops[0].ID != "p1" || hops[1].ID != "s1" {
		t.Fatalf("ExpandServer hops=%+v err=%v", hops, err)
	}
}

func TestExpandEmptyAndInvalid(t *testing.T) {
	resolver := testResolver(nil, nil, []Route{{ID: "empty"}, {ID: "bad", Hops: []RouteHop{{Kind: "wat", ID: "x"}}}})
	_, _, err := ExpandRouteID("empty", resolver)
	var expandErr *ExpandError
	if err == nil || !asExpandError(err, &expandErr) || expandErr.Kind != ExpandEmptyRoute {
		t.Fatalf("empty error = %v (%#v)", err, expandErr)
	}
	_, _, err = ExpandRouteID("bad", resolver)
	if err == nil || !asExpandError(err, &expandErr) || expandErr.Kind != ExpandInvalidKind {
		t.Fatalf("invalid kind error = %v (%#v)", err, expandErr)
	}
}

func TestValidateReferenceGraphFindsDangling(t *testing.T) {
	resolver := testResolver(
		[]Server{{ID: "s1", Host: "10.0.0.1", Port: 22, UpstreamRouteID: "missing"}},
		nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "s1"}, {Kind: HopProxy, ID: "ghost"}}}},
	)
	issues := ValidateReferenceGraph(resolver)
	var missingRoute, missingEntity bool
	for _, issue := range issues {
		switch issue.Kind {
		case IssueMissingRoute:
			missingRoute = true
		case IssueMissingEntity:
			missingEntity = true
		}
	}
	if !missingRoute || !missingEntity {
		t.Fatalf("issues = %+v", issues)
	}
}

func asExpandError(err error, target **ExpandError) bool {
	for err != nil {
		if e, ok := err.(*ExpandError); ok {
			*target = e
			return true
		}
		type unwrapper interface{ Unwrap() error }
		u, ok := err.(unwrapper)
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}
