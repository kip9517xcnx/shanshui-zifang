package desktop

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshkeys"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func init() {
	events := []string{
		"server:list-request", "server:save", "server:delete", "server:test", "server:test-draft",
		"server:connect", "server:stop",
		"server:hostkey-confirm", "server:hostkey-reject", "server:reset-hostkey",
		"routeproxy:list-request", "routeproxy:save", "routeproxy:delete", "routeproxy:test",
		"route:list-request", "route:save", "route:delete", "route:test", "route:preview",
		"tor:sessions-request", "tor:circuits-request",
		"forward:list-request", "forward:save", "forward:delete", "forward:start", "forward:stop",
		"browser:list-request", "browser:save", "browser:delete", "browser:open",
		"browser:whitelist-save",
	}
	for _, name := range events {
		application.RegisterEvent[map[string]any](name)
	}
}

func (d *desktopApp) registerRuntimeEvents(app *application.App) {
	app.Event.On("tor:sessions-request", d.onTorSessions)
	app.Event.On("tor:circuits-request", d.onTorCircuits)
	app.Event.On("server:list-request", func(_ *application.CustomEvent) { d.emitRuntimeLists() })
	app.Event.On("server:save", d.onServerSave)
	app.Event.On("server:delete", d.onServerDelete)
	app.Event.On("server:test", d.onServerTest)
	app.Event.On("server:test-draft", d.onServerTestDraft)
	app.Event.On("server:connect", d.onServerConnect)
	app.Event.On("server:stop", d.onServerStop)
	app.Event.On("server:hostkey-confirm", d.onServerHostKeyConfirm)
	app.Event.On("server:hostkey-reject", d.onServerHostKeyReject)
	app.Event.On("server:reset-hostkey", d.onServerResetHostKey)

	app.Event.On("routeproxy:list-request", func(_ *application.CustomEvent) { d.emitRuntimeLists() })
	app.Event.On("routeproxy:save", d.onRouteProxySave)
	app.Event.On("routeproxy:delete", d.onRouteProxyDelete)
	app.Event.On("routeproxy:test", d.onRouteProxyTest)

	app.Event.On("route:list-request", func(_ *application.CustomEvent) { d.emitRuntimeLists() })
	app.Event.On("route:save", d.onRouteSave)
	app.Event.On("route:delete", d.onRouteDelete)
	app.Event.On("route:test", d.onRouteTest)
	app.Event.On("route:preview", d.onRoutePreview)

	app.Event.On("forward:list-request", func(_ *application.CustomEvent) { d.emitRuntimeLists() })
	app.Event.On("forward:save", d.onForwardSave)
	app.Event.On("forward:delete", d.onForwardDelete)
	app.Event.On("forward:start", d.onForwardStart)
	app.Event.On("forward:stop", d.onForwardStop)

	app.Event.On("browser:list-request", func(_ *application.CustomEvent) { app.Event.Emit("browser:list", d.browserViews()) })
	app.Event.On("browser:save", d.onBrowserSave)
	app.Event.On("browser:delete", d.onBrowserDelete)
	app.Event.On("browser:open", d.onBrowserOpen)
	app.Event.On("browser:whitelist-save", d.onBrowserWhitelistSave)
}

func eventMap(data any) (map[string]any, bool) {
	if m, ok := data.(map[string]any); ok {
		return m, true
	}
	return nil, false
}

func boolValue(v any) bool {
	switch value := v.(type) {
	case bool:
		return value
	case string:
		return value == "1" || strings.EqualFold(value, "true")
	default:
		return false
	}
}

func stringValue(v any) string {
	switch value := v.(type) {
	case string:
		return value
	case nil:
		return ""
	default:
		return fmt.Sprint(value)
	}
}

func intValue(v any) int {
	switch value := v.(type) {
	case int:
		return value
	case int32:
		return int(value)
	case int64:
		return int(value)
	case float64:
		return int(value)
	case string:
		parsed, _ := strconv.Atoi(value)
		return parsed
	default:
		return 0
	}
}

func stringListValue(v any) []string {
	rows, ok := v.([]any)
	if !ok {
		if values, ok := v.([]string); ok {
			return append([]string(nil), values...)
		}
		return nil
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		if text, ok := row.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func stringSliceValue(v any) []string { return stringListValue(v) }

func newRuntimeID(prefix string) string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("%s%d", prefix, time.Now().UnixNano())
	}
	return prefix + hex.EncodeToString(raw[:])
}

func (d *desktopApp) findServer(id string) (route.Server, bool) {
	if d.store == nil || id == "" {
		return route.Server{}, false
	}
	for _, server := range d.store.Servers() {
		if server.ID == id {
			return server, true
		}
	}
	return route.Server{}, false
}

func (d *desktopApp) findProxy(id string) (route.Proxy, bool) {
	if d.store == nil || id == "" {
		return route.Proxy{}, false
	}
	for _, proxy := range d.store.Proxies() {
		if proxy.ID == id {
			return proxy, true
		}
	}
	return route.Proxy{}, false
}

func (d *desktopApp) findRoute(id string) (route.Route, bool) {
	if d.store == nil || id == "" {
		return route.Route{}, false
	}
	for _, r := range d.store.Routes() {
		if r.ID == id {
			return r, true
		}
	}
	return route.Route{}, false
}

func (d *desktopApp) findForward(id string) (route.ForwardRule, bool) {
	if d.store == nil || id == "" {
		return route.ForwardRule{}, false
	}
	for _, rule := range d.store.ForwardRules() {
		if rule.ID == id {
			return rule, true
		}
	}
	return route.ForwardRule{}, false
}

func (d *desktopApp) findBrowser(id string) (route.Browser, bool) {
	return d.browserByID(id)
}

func (d *desktopApp) emitRuntimeError(event, requestID, message string) {
	log.Printf("%s: %s", event, message)
	if d.app != nil {
		d.app.Event.Emit(event, map[string]any{"requestId": requestID, "message": message})
	}
}

func (d *desktopApp) emitRuntimeSaved(event, requestID, id string) {
	if d.app == nil {
		return
	}
	// Publish once, after any session restart and before the editor selects the saved item.
	d.emitRuntimeLists()
	d.app.Event.Emit(event, map[string]any{"requestId": requestID, "id": id})
}

func (d *desktopApp) entityInUse(kind, id string) bool {
	if id == "" {
		return false
	}
	resolver := d.routeSnapshot()
	if d.routeManager != nil {
		for key, st := range d.routeManager.Statuses() {
			if strings.HasPrefix(key, "wallet:") {
				hops, _, err := route.ExpandRouteID(st.RouteID, resolver)
				if (kind == "route" && st.RouteID == id) || (err == nil && expandedUses(hops, kind, id)) {
					return true
				}
			}
		}
	}
	d.runtimeMu.Lock()
	browserIDs := make([]string, 0, len(d.browserRuntimes))
	for browserID := range d.browserRuntimes {
		browserIDs = append(browserIDs, browserID)
	}
	d.runtimeMu.Unlock()
	for _, browserID := range browserIDs {
		browser, ok := d.browserByID(browserID)
		if !ok || browser.RouteID == "" {
			continue
		}
		if rt := d.browserRuntimeByID(browserID); rt != nil {
			switch rt.Status().State {
			case string(route.StateFailed), string(route.StateWaitingHostKey), string(route.StateStopped):
				continue
			}
		}
		expanded, _, err := route.ExpandRouteID(browser.RouteID, resolver)
		if err != nil {
			continue
		}
		if expandedUses(expanded, kind, id) {
			return true
		}
	}
	if d.forwards != nil {
		for _, status := range d.forwards.Statuses() {
			if !status.Running {
				continue
			}
			if status.RouteState == string(route.StateFailed) || status.RouteState == string(route.StateWaitingHostKey) {
				continue
			}
			expanded, _, err := route.ExpandServer(status.ServerID, resolver)
			if err != nil {
				continue
			}
			if expandedUses(expanded, kind, id) {
				return true
			}
		}
	}
	return false
}

func expandedUses(expanded []route.ExpandedHop, kind, id string) bool {
	for _, hop := range expanded {
		switch kind {
		case "server":
			if hop.Kind == route.HopServer && hop.ID == id {
				return true
			}
		case "proxy":
			if hop.Kind == route.HopProxy && hop.ID == id {
				return true
			}
		case "route":
			if hop.OriginRouteID == id {
				return true
			}
		}
	}
	return false
}

func (d *desktopApp) onServerSave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("server:save-error", "", "服务器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	if d.store == nil {
		d.emitRuntimeError("server:save-error", requestID, "加密配置尚未解锁")
		return
	}
	id := stringValue(m["id"])
	existing, hasExisting := d.findServer(id)
	if hasExisting && d.entityInUse("server", id) {
		d.emitRuntimeError("server:save-error", requestID, "服务器正在使用，请先关闭相关浏览器或停止转发")
		return
	}
	server, err := d.serverCandidate(m, existing, hasExisting)
	if err != nil {
		d.emitRuntimeError("server:save-error", requestID, err.Error())
		return
	}
	if _, _, err := route.ExpandServerDraft(server, d.routeSnapshot()); err != nil {
		d.emitRuntimeError("server:save-error", requestID, err.Error())
		return
	}
	id = server.ID
	if err := d.store.PutServer(server); err != nil {
		d.emitRuntimeError("server:save-error", requestID, "保存服务器失败："+err.Error())
		return
	}
	_, hadSession := d.serverOwnStatus(id)
	d.refreshRouteRuntime()
	if hadSession {
		// The session keeps the hops it was built with, so reopen it to pick up
		// the new address, credentials or entry route.
		d.stopServer(id)
		if err := d.startServer(id); err != nil {
			log.Printf("restart server session %s: %v", id, err)
		}
	}
	d.emitRuntimeSaved("server:saved", requestID, id)
	log.Printf("server saved: %s (%s)", server.Name, id)
}

func (d *desktopApp) serverCandidate(m map[string]any, existing route.Server, hasExisting bool) (route.Server, error) {
	id := stringValue(m["id"])
	if id == "" {
		id = newRuntimeID("srv_")
	}
	authType := stringValue(m["authType"])
	if authType != route.AuthPassword && authType != route.AuthKey {
		return route.Server{}, fmt.Errorf("认证方式无效")
	}
	password := stringValue(m["password"])
	keyPath := strings.TrimSpace(stringValue(m["keyPath"]))
	keyPassphrase := stringValue(m["keyPassphrase"])
	if hasExisting && existing.AuthType == authType {
		if password == "" {
			password = existing.Password
		}
		if keyPath == "" {
			keyPath = existing.KeyPath
		}
		if keyPassphrase == "" && sshkeys.PathID(keyPath) == sshkeys.PathID(existing.KeyPath) {
			keyPassphrase = existing.KeyPassphrase
		}
	}
	name := strings.TrimSpace(stringValue(m["name"]))
	host := strings.TrimSpace(stringValue(m["host"]))
	port := intValue(m["port"])
	user := strings.TrimSpace(stringValue(m["user"]))
	upstream := stringValue(m["upstreamRouteId"])
	autoConnect := existing.AutoConnect
	if raw, ok := m["autoConnect"]; ok {
		enabled := boolValue(raw)
		autoConnect = &enabled
	}
	if name == "" {
		name = host
	}
	server := route.Server{
		ID: id, Name: name, Host: host, Port: port, User: user,
		AuthType: authType, Password: password, KeyPath: keyPath, KeyPassphrase: keyPassphrase,
		UpstreamRouteID: upstream, AutoConnect: autoConnect,
	}
	if raw, ok := m["port"].(float64); ok && raw != float64(port) {
		return route.Server{}, fmt.Errorf("端口必须是整数")
	}
	if server.AuthType == route.AuthKey && server.KeyPath == "" {
		return route.Server{}, fmt.Errorf("私钥路径不能为空")
	}
	if server.AuthType == route.AuthPassword && server.Password == "" {
		return route.Server{}, fmt.Errorf("密码不能为空")
	}
	if err := server.ValidateShape(); err != nil {
		return route.Server{}, err
	}
	if upstream != "" {
		if _, ok := d.findRoute(upstream); !ok {
			return route.Server{}, fmt.Errorf("入口链路不存在")
		}
	}
	return server, nil
}

func (d *desktopApp) validateProxyCandidate(candidate route.Proxy) error {
	proxies := d.store.Proxies()
	replaced := false
	for i := range proxies {
		if proxies[i].ID == candidate.ID {
			proxies[i] = candidate
			replaced = true
		}
	}
	if !replaced {
		proxies = append(proxies, candidate)
	}
	snapshot := route.NewSnapshot(d.store.Servers(), proxies, d.store.Routes(), d.store.ForwardRules(), d.store.Browsers())
	_, _, err := route.ExpandRoute(route.Route{
		ID:   "runtime:proxy:" + candidate.ID,
		Hops: []route.RouteHop{{Kind: route.HopProxy, ID: candidate.ID}},
	}, snapshot)
	return err
}

func (d *desktopApp) onServerDelete(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("server:delete-error", "", "服务器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["id"])
	if d.store == nil || id == "" {
		d.emitRuntimeError("server:delete-error", requestID, "服务器不存在")
		return
	}
	if d.routeManager != nil {
		if ok, refs := d.routeManager.CanDeleteServer(id); !ok {
			d.emitRuntimeError("server:delete-error", requestID, fmt.Sprintf("服务器仍被 %d 个对象引用，请先解除引用", len(refs)))
			return
		}
	}
	if d.entityInUse("server", id) {
		d.emitRuntimeError("server:delete-error", requestID, "服务器正在使用，请先关闭相关浏览器或停止转发")
		return
	}
	if err := d.store.DeleteServer(id); err != nil {
		d.emitRuntimeError("server:delete-error", requestID, "删除服务器失败："+err.Error())
		return
	}
	d.stopServer(id)
	if d.routeManager != nil {
		d.routeManager.SetServerDisabled(id, false)
	}
	d.setServerStopped(id, false)
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("server:deleted", requestID, id)
}

func (d *desktopApp) onServerTest(event *application.CustomEvent) {
	m, _ := eventMap(event.Data)
	requestID := stringValue(m["requestId"])
	if m == nil || d.routeManager == nil {
		d.emitRuntimeError("server:test-error", requestID, "链路运行时尚未初始化")
		return
	}
	id := stringValue(m["id"])
	steps, err := d.routeManager.TestServer(id)
	d.emitDiagnosticResult("server", requestID, id, steps, err)
}

func (d *desktopApp) onServerTestDraft(event *application.CustomEvent) {
	m, _ := eventMap(event.Data)
	requestID := stringValue(m["requestId"])
	if m == nil || d.routeManager == nil || d.store == nil {
		d.emitRuntimeError("server:test-error", requestID, "链路运行时尚未初始化")
		return
	}
	existing, hasExisting := d.findServer(stringValue(m["id"]))
	server, err := d.serverCandidate(m, existing, hasExisting)
	if err != nil {
		d.emitRuntimeError("server:test-error", requestID, err.Error())
		return
	}
	steps, err := d.routeManager.TestServerDraft(server)
	d.emitDiagnosticResult("server", requestID, server.ID, steps, err)
}

func (d *desktopApp) emitDiagnosticResult(source, requestID, id string, steps []route.HopResult, err error) {
	d.broadcastHostKeyPending()
	payload := map[string]any{"id": id, "requestId": requestID, "ok": err == nil, "steps": steps}
	if err != nil {
		payload["error"] = err.Error()
		log.Printf("%s[%s] test failed: %v", source, id, err)
	} else {
		log.Printf("%s[%s] test passed: %d hops", source, id, len(steps))
	}
	if d.app != nil {
		d.app.Event.Emit(source+":test-result", payload)
	}
}

func (d *desktopApp) onServerHostKeyConfirm(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok || d.sshauth == nil {
		d.emitRuntimeError("server:hostkey-error", "", "主机密钥服务尚未初始化")
		return
	}
	address := stringValue(m["address"])
	fingerprint := stringValue(m["fingerprint"])
	if err := d.sshauth.Confirm(address, fingerprint); err != nil {
		d.emitRuntimeError("server:hostkey-error", "", err.Error())
		return
	}
	d.clearHostKeyPending(address)
	d.startAutoConnect()
	if d.app != nil {
		d.app.Event.Emit("server:hostkey-resolved", map[string]any{"address": address, "accepted": true})
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) onServerHostKeyReject(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok || d.sshauth == nil {
		return
	}
	address := stringValue(m["address"])
	reason := stringValue(m["reason"])
	if reason == "" {
		reason = "用户拒绝"
	}
	_ = d.sshauth.Reject(address, reason)
	d.clearHostKeyPending(address)
	if d.app != nil {
		d.app.Event.Emit("server:hostkey-resolved", map[string]any{"address": address, "accepted": false})
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) onServerResetHostKey(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok || d.sshauth == nil {
		return
	}
	address := stringValue(m["address"])
	if err := d.sshauth.ResetKnownHost(address); err != nil {
		d.emitRuntimeError("server:hostkey-error", "", err.Error())
		return
	}
	d.clearHostKeyPending(address)
	if d.app != nil {
		d.app.Event.Emit("server:hostkey-reset", map[string]any{"address": address})
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) onRouteProxySave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("routeproxy:save-error", "", "代理参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	if d.store == nil {
		d.emitRuntimeError("routeproxy:save-error", requestID, "加密配置尚未解锁")
		return
	}
	id := stringValue(m["id"])
	existing, hasExisting := d.findProxy(id)
	if hasExisting && d.entityInUse("proxy", id) {
		d.emitRuntimeError("routeproxy:save-error", requestID, "代理正在使用，请先关闭相关浏览器或停止转发")
		return
	}
	if id == "" {
		id = newRuntimeID("pxy_")
	}
	password := stringValue(m["password"])
	if hasExisting && password == "" {
		password = existing.Password
	}
	name := strings.TrimSpace(stringValue(m["name"]))
	host := strings.TrimSpace(stringValue(m["host"]))
	port := intValue(m["port"])
	if name == "" {
		name = fmt.Sprintf("%s:%d", host, port)
	}
	upstream := stringValue(m["upstreamRouteId"])
	proxy := route.Proxy{
		ID: id, Name: name, Type: route.ProxyTypeSOCKS5, Host: host, Port: port,
		Username: strings.TrimSpace(stringValue(m["username"])), Password: password,
		UpstreamRouteID: upstream,
	}
	if err := proxy.ValidateShape(); err != nil {
		d.emitRuntimeError("routeproxy:save-error", requestID, err.Error())
		return
	}
	if upstream != "" {
		if _, ok := d.findRoute(upstream); !ok {
			d.emitRuntimeError("routeproxy:save-error", requestID, "入口链路不存在")
			return
		}
	}
	if err := d.validateProxyCandidate(proxy); err != nil {
		d.emitRuntimeError("routeproxy:save-error", requestID, err.Error())
		return
	}
	if err := d.store.PutProxy(proxy); err != nil {
		d.emitRuntimeError("routeproxy:save-error", requestID, "保存代理失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("routeproxy:saved", requestID, id)
}

func (d *desktopApp) onRouteProxyDelete(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("routeproxy:delete-error", "", "代理参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["id"])
	if d.store == nil || id == "" {
		d.emitRuntimeError("routeproxy:delete-error", requestID, "代理不存在")
		return
	}
	if d.routeManager != nil {
		if ok, refs := d.routeManager.CanDeleteProxy(id); !ok {
			d.emitRuntimeError("routeproxy:delete-error", requestID, fmt.Sprintf("代理仍被 %d 个链路引用，请先解除引用", len(refs)))
			return
		}
	}
	if d.entityInUse("proxy", id) {
		d.emitRuntimeError("routeproxy:delete-error", requestID, "代理正在使用")
		return
	}
	if err := d.store.DeleteProxy(id); err != nil {
		d.emitRuntimeError("routeproxy:delete-error", requestID, "删除代理失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("routeproxy:deleted", requestID, id)
}

func (d *desktopApp) onRouteProxyTest(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok || d.routeManager == nil {
		d.emitRuntimeError("routeproxy:test-result", "", "链路运行时尚未初始化")
		return
	}
	id := stringValue(m["id"])
	requestID := stringValue(m["requestId"])
	steps, err := d.routeManager.TestProxy(id)
	d.emitDiagnosticResult("routeproxy", requestID, id, steps, err)
}

func parseRouteHops(v any) []route.RouteHop {
	rows, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]route.RouteHop, 0, len(rows))
	for _, row := range rows {
		m, ok := row.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, route.RouteHop{Kind: stringValue(m["kind"]), ID: stringValue(m["id"])})
	}
	return out
}

func (d *desktopApp) onRouteSave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("route:save-error", "", "链路参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	if d.store == nil {
		d.emitRuntimeError("route:save-error", requestID, "加密配置尚未解锁")
		return
	}
	id := stringValue(m["id"])
	if id != "" && d.entityInUse("route", id) {
		d.emitRuntimeError("route:save-error", requestID, "链路正在使用，请先关闭相关浏览器或停止转发")
		return
	}
	if id == "" {
		id = newRuntimeID("rte_")
	}
	name := strings.TrimSpace(stringValue(m["name"]))
	if name == "" {
		name = "链路"
	}
	hops := parseRouteHops(m["hops"])
	r := route.Route{ID: id, Name: name, Hops: hops}
	if err := r.ValidateShape(); err != nil {
		d.emitRuntimeError("route:save-error", requestID, err.Error())
		return
	}
	if err := d.validateRouteCandidate(r); err != nil {
		d.emitRuntimeError("route:save-error", requestID, err.Error())
		return
	}
	if err := d.store.PutRoute(r); err != nil {
		d.emitRuntimeError("route:save-error", requestID, "保存链路失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("route:saved", requestID, id)
}

func (d *desktopApp) validateRouteCandidate(candidate route.Route) error {
	routes := d.store.Routes()
	replaced := false
	for i := range routes {
		if routes[i].ID == candidate.ID {
			routes[i] = candidate
			replaced = true
		}
	}
	if !replaced {
		routes = append(routes, candidate)
	}
	snapshot := route.NewSnapshot(d.store.Servers(), d.store.Proxies(), routes, d.store.ForwardRules(), d.store.Browsers())
	if _, _, err := route.ExpandRoute(candidate, snapshot); err != nil {
		return err
	}
	for _, issue := range route.ValidateReferenceGraphWithRoutes(snapshot.Routes, snapshot) {
		return fmt.Errorf("%s", issue.Message)
	}
	return nil
}

func (d *desktopApp) onRouteDelete(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("route:delete-error", "", "链路参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["id"])
	if d.store == nil || id == "" {
		d.emitRuntimeError("route:delete-error", requestID, "链路不存在")
		return
	}
	if d.routeManager != nil {
		if ok, refs := d.routeManager.CanDeleteRoute(id); !ok {
			d.emitRuntimeError("route:delete-error", requestID, fmt.Sprintf("链路仍被 %d 个对象引用，请先解除引用", len(refs)))
			return
		}
	}
	if d.entityInUse("route", id) {
		d.emitRuntimeError("route:delete-error", requestID, "链路正在使用")
		return
	}
	if err := d.store.DeleteRoute(id); err != nil {
		d.emitRuntimeError("route:delete-error", requestID, "删除链路失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("route:deleted", requestID, id)
}

func (d *desktopApp) onRouteTest(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok || d.routeManager == nil {
		d.emitRuntimeError("route:test-result", "", "链路运行时尚未初始化")
		return
	}
	id := stringValue(m["id"])
	requestID := stringValue(m["requestId"])
	steps, err := d.routeManager.TestRoute(id)
	d.emitDiagnosticResult("route", requestID, id, steps, err)
}

func (d *desktopApp) onRoutePreview(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("route:preview-error", "", "链路参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	candidate := route.Route{ID: stringValue(m["id"]), Name: "预览", Hops: parseRouteHops(m["hops"])}
	if candidate.ID != "" && len(candidate.Hops) == 0 {
		if saved, ok := d.findRoute(candidate.ID); ok {
			candidate = saved
		}
	}
	if len(candidate.Hops) == 0 {
		d.emitRuntimeError("route:preview-error", requestID, "链路为空")
		return
	}
	snapshot := d.routeSnapshot()
	expanded, warnings, err := route.ExpandRoute(candidate, snapshot)
	payload := map[string]any{"requestId": requestID, "error": "", "warnings": []string{}}
	if err != nil {
		payload["error"] = err.Error()
	} else {
		hops := make([]ExpandedHopView, 0, len(expanded))
		for _, hop := range expanded {
			hops = append(hops, ExpandedHopView{
				Kind: hop.Kind, ID: hop.ID, Name: hop.Name, Address: hop.Address,
				OriginRouteID: hop.OriginRouteID, Depth: hop.Depth, Inserted: hop.Inserted, Index: hop.Index,
			})
		}
		payload["expanded"] = hops
		messages := make([]string, 0, len(warnings))
		for _, warning := range warnings {
			messages = append(messages, warning.Message)
		}
		payload["warnings"] = messages
	}
	if d.app != nil {
		d.app.Event.Emit("route:preview-result", payload)
	}
}

func (d *desktopApp) onForwardSave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("forward:save-error", "", "转发参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	if d.store == nil {
		d.emitRuntimeError("forward:save-error", requestID, "加密配置尚未解锁")
		return
	}
	id := stringValue(m["id"])
	if id != "" && d.forwardRunning(id) {
		d.emitRuntimeError("forward:save-error", requestID, "转发正在运行，请先停止再修改")
		return
	}
	if id == "" {
		id = newRuntimeID("fwd_")
	}
	serverID := stringValue(m["serverId"])
	if _, ok := d.findServer(serverID); !ok {
		d.emitRuntimeError("forward:save-error", requestID, "服务器不存在")
		return
	}
	rule := route.ForwardRule{
		ID: id, Name: strings.TrimSpace(stringValue(m["name"])), ServerID: serverID,
		LocalPort: intValue(m["localPort"]), RemoteHost: strings.TrimSpace(stringValue(m["remoteHost"])),
		RemotePort: intValue(m["remotePort"]), AutoStart: boolValue(m["autoStart"]),
	}
	if rule.Name == "" {
		rule.Name = fmt.Sprintf("127.0.0.1:%d → %s:%d", rule.LocalPort, rule.RemoteHost, rule.RemotePort)
	}
	if err := rule.ValidateShape(); err != nil {
		d.emitRuntimeError("forward:save-error", requestID, err.Error())
		return
	}
	for _, existing := range d.store.ForwardRules() {
		if existing.ID != rule.ID && existing.LocalPort == rule.LocalPort {
			d.emitRuntimeError("forward:save-error", requestID, fmt.Sprintf("本地端口 %d 已被其他转发使用", rule.LocalPort))
			return
		}
	}
	if err := d.store.PutForwardRule(rule); err != nil {
		d.emitRuntimeError("forward:save-error", requestID, "保存转发失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("forward:saved", requestID, id)
}

func (d *desktopApp) forwardRunning(id string) bool {
	if d.forwards == nil {
		return false
	}
	for _, status := range d.forwards.Statuses() {
		if status.ID == id {
			return status.Running
		}
	}
	return false
}

func (d *desktopApp) onForwardDelete(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("forward:delete-error", "", "转发参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["id"])
	if d.store == nil || id == "" {
		d.emitRuntimeError("forward:delete-error", requestID, "转发不存在")
		return
	}
	if d.forwards != nil {
		_ = d.setForwardRunning(id, false)
	}
	if err := d.store.DeleteForwardRule(id); err != nil {
		d.emitRuntimeError("forward:delete-error", requestID, "删除转发失败："+err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.emitRuntimeSaved("forward:deleted", requestID, id)
}

// setForwardRunning keeps the main window and tray on the same path.
func (d *desktopApp) setForwardRunning(id string, start bool) error {
	if d.forwards == nil {
		return fmt.Errorf("转发运行时尚未初始化")
	}
	d.autoStartMu.Lock()
	var err error
	if start {
		err = d.forwards.Start(id)
	} else {
		err = d.forwards.Stop(id)
	}
	if err == nil {
		if d.autoStarted == nil {
			d.autoStarted = map[string]bool{}
		}
		d.autoStarted["forward:"+id] = true
	}
	d.autoStartMu.Unlock()
	d.refreshForwardBrowserPolicies()
	d.emitRuntimeLists()
	if start && err == nil {
		d.broadcastHostKeyPending()
	}
	return err
}

func (d *desktopApp) onForwardStart(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("forward:error", "", "转发参数无效")
		return
	}
	id := stringValue(m["id"])
	requestID := stringValue(m["requestId"])
	if err := d.setForwardRunning(id, true); err != nil {
		d.emitRuntimeError("forward:error", requestID, err.Error())
		return
	}
	if d.app != nil {
		d.app.Event.Emit("forward:started", map[string]any{"id": id, "requestId": requestID})
	}
}

func (d *desktopApp) onForwardStop(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("forward:error", "", "转发参数无效")
		return
	}
	id := stringValue(m["id"])
	requestID := stringValue(m["requestId"])
	if err := d.setForwardRunning(id, false); err != nil {
		d.emitRuntimeError("forward:error", requestID, err.Error())
		return
	}
	if d.app != nil {
		d.app.Event.Emit("forward:stopped", map[string]any{"id": id, "requestId": requestID})
	}
}

func (d *desktopApp) onBrowserSave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("browser:save-error", "", "浏览器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	if d.store == nil {
		d.emitRuntimeError("browser:save-error", requestID, "加密配置尚未解锁")
		return
	}
	id := stringValue(m["id"])
	existing, hasExisting := d.findBrowser(id)
	routeID := stringValue(m["routeId"])
	if routeID != "" {
		if _, ok := d.findRoute(routeID); !ok {
			d.emitRuntimeError("browser:save-error", requestID, "绑定的链路不存在")
			return
		}
	}
	if id == "" {
		id = newRuntimeID("brw_")
	}
	name := strings.TrimSpace(stringValue(m["name"]))
	if name == "" {
		name = "浏览器"
	}
	restoreMode := route.SessionRestoreAsk
	if hasExisting {
		restoreMode = existing.SessionRestoreMode
	}
	if raw, ok := m["sessionRestoreMode"]; ok {
		restoreMode = route.BrowserSessionRestoreMode(stringValue(raw))
	}
	browser := route.Browser{ID: id, Name: name, RouteID: routeID, SessionRestoreMode: route.NormalizeSessionRestoreMode(restoreMode)}
	browser.RestoreTemporaryTabs = existing.RestoreTemporaryTabs
	if raw, ok := m["restoreTemporaryTabs"]; ok {
		browser.RestoreTemporaryTabs = boolValue(raw)
	}
	if browser.EffectiveSessionRestoreMode() == route.SessionRestoreNever {
		browser.RestoreTemporaryTabs = false
	}
	browser.TimeZone = existing.TimeZone
	if raw, ok := m["timeZone"]; ok {
		browser.TimeZone = stringValue(raw)
	}
	// The switch only applies to a route-bound browser, so a local-only browser
	// always stores false, whatever the form sent.
	if raw, ok := m["disableDomainWhitelist"]; ok {
		browser.DisableDomainWhitelist = boolValue(raw) && routeID != ""
	} else if hasExisting {
		browser.DisableDomainWhitelist = existing.DisableDomainWhitelist && routeID != ""
	}
	if hasExisting {
		browser.LegacyTunnelID = existing.LegacyTunnelID
	}
	if err := browser.ValidateShape(); err != nil {
		d.emitRuntimeError("browser:save-error", requestID, err.Error())
		return
	}
	if err := d.saveBrowserConfig(browser); err != nil {
		d.emitRuntimeError("browser:save-error", requestID, err.Error())
		return
	}
	d.refreshRouteRuntime()
	d.refreshTunnelProxyAllow(id)
	d.updateTunnelTabPolicy(id)
	d.emitRuntimeSaved("browser:saved", requestID, id)
}

func (d *desktopApp) saveBrowserConfig(browser route.Browser) error {
	if browser.ID == route.LocalBrowserID && browser.RouteID != "" {
		return fmt.Errorf("内置本机浏览器仅可访问本机转发，请新建浏览器绑定外部链路")
	}
	unlock := d.lockBrowser(d.hostKeyForTunnel(browser.ID))
	defer unlock()
	previous, exists := d.findBrowser(browser.ID)
	// Older builds could save a route on the reserved local browser even
	// though its runtime always enforced local-only access.
	routeChanged := exists && browser.ID != route.LocalBrowserID && previous.RouteID != browser.RouteID
	if routeChanged {
		// A closed window may keep its controller warm for another minute.
		// Release that controller before reusing the proxy identity.
		slot := d.browserHosts[d.hostKeyForTunnel(browser.ID)]
		if slot != nil && slot.idleTimer != nil {
			d.releaseIdleBrowserLocked(slot)
		}
		if d.browserOpenLocked(browser.ID) {
			return fmt.Errorf("请先关闭这个浏览器窗口，再切换链路")
		}
	}
	if err := d.store.PutBrowser(browser); err != nil {
		return fmt.Errorf("保存浏览器失败：%w", err)
	}
	if routeChanged {
		d.retireBrowserBindingLocked(browser.ID)
	}
	if err := d.pruneBrowserSession(browser); err != nil {
		return fmt.Errorf("设置已保存，清理标签恢复记录失败：%w", err)
	}
	return nil
}

func (d *desktopApp) browserOpenLocked(id string) bool {
	slot := d.browserHosts[d.hostKeyForTunnel(id)]
	return slot != nil && slot.browserID == id && slot.host != nil && slot.host.Alive()
}

func (d *desktopApp) onBrowserDelete(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("browser:delete-error", "", "浏览器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["id"])
	if d.store == nil || id == "" {
		d.emitRuntimeError("browser:delete-error", requestID, "浏览器不存在")
		return
	}
	if err := d.deleteBrowserConfig(id, boolValue(m["removeProfile"])); err != nil {
		d.emitRuntimeError("browser:delete-error", requestID, err.Error())
		return
	}
	if err := d.store.ClearDeletedBrowserSessions(d.clearDeletedBrowser); err != nil {
		d.emitBrowserError("浏览器配置已删除，部分资料仍在使用。下次解锁设置时会重试清理。")
	}
	d.refreshRouteRuntime()
	d.emitSiteList()
	d.emitRuntimeSaved("browser:deleted", requestID, id)
}

func (d *desktopApp) browserProfileRoot(id string) string {
	if d.browserDataDir == "" {
		return ""
	}
	return d.browserHostDataDir(d.hostKeyForTunnel(id))
}

func (d *desktopApp) clearDeletedBrowser(id string) error {
	if dir := d.browserProfileRoot(id); dir != "" {
		if err := mullvad.ResolveProfileRemoval(dir, id, true); err != nil {
			return err
		}
	}
	if d.session == nil {
		return fmt.Errorf("标签恢复存储尚未就绪")
	}
	return d.session.ClearTunnel(id)
}

func (d *desktopApp) deleteBrowserConfig(id string, removeProfile bool) error {
	unlock := d.lockBrowser(d.hostKeyForTunnel(id))
	defer unlock()
	if _, exists := d.findBrowser(id); !exists {
		return fmt.Errorf("浏览器不存在")
	}
	d.releaseIdleBrowserLocked(d.browserHosts[d.hostKeyForTunnel(id)])
	if d.browserOpenLocked(id) {
		return fmt.Errorf("请先关闭这个浏览器窗口，再删除")
	}
	dir := d.browserProfileRoot(id)
	if dir != "" {
		if err := mullvad.ResolveProfileRemoval(dir, id, false); err != nil {
			return err
		}
	}
	if removeProfile {
		if err := d.browserIOLocked(func() error { return mullvad.StageProfileRemoval(dir, id) }); err != nil {
			return fmt.Errorf("请检查浏览器资料是否仍在使用：%w", err)
		}
	}
	if err := d.store.DeleteBrowser(id); err != nil {
		if removeProfile {
			if restoreErr := mullvad.ResolveProfileRemoval(dir, id, false); restoreErr != nil {
				return fmt.Errorf("删除中断，待恢复浏览器资料：%w", restoreErr)
			}
		}
		return fmt.Errorf("删除浏览器失败：%w", err)
	}
	d.retireBrowserBindingLocked(id)
	return nil
}

func (d *desktopApp) onBrowserOpen(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("browser:open-error", "", "浏览器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	id := stringValue(m["browserId"])
	if id == "" {
		id = stringValue(m["id"])
	}
	siteName := stringValue(m["siteName"])
	if siteName == "" {
		browser, _ := d.findBrowser(id)
		siteName = browser.Name
	}
	if err := d.openBrowserHost(OpenBrowserRequest{
		ExpectedRouteID: stringValue(m["expectedRouteId"]),
		BrowserID:       id, TunnelID: id, SiteID: stringValue(m["siteId"]), SiteName: siteName, URL: stringValue(m["url"]),
	}); err != nil {
		d.emitRuntimeError("browser:open-error", requestID, err.Error())
		return
	}
	if d.app != nil {
		d.app.Event.Emit("browser:opened", map[string]string{"requestId": requestID, "id": id})
	}
}

func (d *desktopApp) onBrowserWhitelistSave(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("browser:whitelist-error", "", "白名单参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	browserID := stringValue(m["browserId"])
	if browserID == "" {
		browserID = stringValue(m["tunnelId"])
	}
	if d.store == nil || browserID == "" {
		d.emitRuntimeError("browser:whitelist-error", requestID, "浏览器不存在")
		return
	}
	hosts := stringListValue(m["hosts"])
	if err := browserpolicy.ValidateValues(hosts); err != nil {
		d.emitRuntimeError("browser:whitelist-error", requestID, err.Error())
		return
	}
	if err := d.store.SetBrowserWhitelist(browserID, hosts); err != nil {
		d.emitRuntimeError("browser:whitelist-error", requestID, "保存白名单失败："+err.Error())
		return
	}
	if rt := d.browserRuntimeByID(browserID); rt != nil {
		rt.SetHosts(d.browserAllowedHosts(browserID))
	}
	d.updateTunnelTabPolicy(browserID)
	d.emitSiteList()
	d.emitRuntimeLists()
	if d.app != nil {
		d.app.Event.Emit("browser:whitelist-saved", map[string]any{"requestId": requestID, "browserId": browserID})
	}
}
