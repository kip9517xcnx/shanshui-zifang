package desktop

import (
	"fmt"
	"log"
	"net"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

// A server session connects one server on its own, independent of the sessions
// that browser routes and forwards open. Stopping a server therefore never
// stops a browser or a forward: they keep their own connection or simply lose
// network. This keeps the server, route, forward and browser layers decoupled.
const serverSessionPrefix = "srv:"

func (d *desktopApp) serverSessionKey(serverID string) string {
	return serverSessionPrefix + serverID
}

func (d *desktopApp) setServerStopped(serverID string, stopped bool) {
	d.runtimeMu.Lock()
	if d.serverStopped == nil {
		d.serverStopped = map[string]bool{}
	}
	if stopped {
		d.serverStopped[serverID] = true
	} else {
		delete(d.serverStopped, serverID)
	}
	d.runtimeMu.Unlock()
}

func (d *desktopApp) serverStoppedFlag(serverID string) bool {
	d.runtimeMu.Lock()
	defer d.runtimeMu.Unlock()
	return d.serverStopped[serverID]
}

func (d *desktopApp) serverOwnStatus(serverID string) (route.Status, bool) {
	if d.routeManager == nil || serverID == "" {
		return route.Status{}, false
	}
	session, ok := d.routeManager.Session(d.serverSessionKey(serverID))
	if !ok {
		return route.Status{}, false
	}
	return session.Status(), true
}

// startServer opens or keeps the server's own session. It is idempotent; an
// error means the server or the route runtime is missing, not that the SSH
// connection failed (that arrives later as a status).
func (d *desktopApp) startServer(serverID string) error {
	if serverID == "" {
		return fmt.Errorf("缺少服务器 ID")
	}
	if d.routeManager == nil {
		return fmt.Errorf("链路运行时尚未初始化")
	}
	if _, ok := d.findServer(serverID); !ok {
		return fmt.Errorf("服务器不存在")
	}
	d.serverCtlMu.Lock()
	defer d.serverCtlMu.Unlock()
	d.routeManager.SetServerDisabled(serverID, false)
	key := d.serverSessionKey(serverID)
	if session, ok := d.routeManager.Session(key); ok {
		// A failed session stays registered and waits for a manual retry; an
		// automatic retry is already running in any other state.
		if session.Status().State == string(route.StateFailed) {
			session.Retry()
		}
		d.setServerStopped(serverID, false)
		return nil
	}
	if _, err := d.routeManager.AcquireServer(key, serverID, func(status route.Status) {
		d.onServerRuntimeStatus(serverID, status)
	}); err != nil {
		return err
	}
	d.setServerStopped(serverID, false)
	log.Printf("server session started: %s", serverID)
	d.emitServerList()
	return nil
}

// stopServer closes the server's own session, including an in-progress retry.
func (d *desktopApp) stopServer(serverID string) {
	if d.routeManager == nil || serverID == "" {
		return
	}
	d.serverCtlMu.Lock()
	d.routeManager.Release(d.serverSessionKey(serverID))
	// Cut every route and forward that traverses this server; they keep their
	// windows and listeners and reconnect once the server starts again.
	d.routeManager.SetServerDisabled(serverID, true)
	d.serverCtlMu.Unlock()
	d.setServerStopped(serverID, true)
	log.Printf("server session stopped: %s", serverID)
	d.emitServerList()
}

func (d *desktopApp) onServerRuntimeStatus(serverID string, status route.Status) {
	d.broadcastHostKeyPending()
	log.Printf("server session %s: %s", serverID, status.State)
	d.emitServerList()
}

func (d *desktopApp) emitServerList() {
	if d.app == nil {
		return
	}
	d.app.Event.Emit("server:list", d.serverViews())
}

// serverPathTrusted reports whether every server hop of the server's own path
// already has a known host key. Auto-connect skips untrusted paths so a launch
// never waits on a host-key prompt.
func (d *desktopApp) serverPathTrusted(serverID string) bool {
	if d.store == nil {
		return false
	}
	expanded, _, err := route.ExpandServer(serverID, d.routeSnapshot())
	if err != nil {
		return false
	}
	for _, hop := range expanded {
		if hop.Kind != route.HopServer {
			continue
		}
		address := fmt.Sprintf("%s:%d", hop.Server.Host, hop.Server.Port)
		if _, ok := d.store.KnownHost(address); !ok {
			return false
		}
	}
	return true
}

// serversWithDirectDownstreamPaths identifies automatic sessions whose first
// implicit direct connection would contact an endpoint used behind another
// hop. Explicit entry routes and saved automatic choices keep their selected
// paths. Legacy aliases sharing an endpoint retain the same check.
func serversWithDirectDownstreamPaths(snapshot route.Snapshot) map[string]bool {
	downstream := map[string]bool{}
	record := func(host string, port int) {
		downstream[strings.ToLower(net.JoinHostPort(host, strconv.Itoa(port)))] = true
	}
	// Preserve the configured downstream positions even when an unrelated hop
	// is missing or the whole route no longer fits the expansion limit.
	for _, saved := range snapshot.Routes {
		for index := 1; index < len(saved.Hops); index++ {
			hop := saved.Hops[index]
			switch hop.Kind {
			case route.HopServer:
				if server, ok := snapshot.Server(hop.ID); ok {
					record(server.Host, server.Port)
				}
			case route.HopProxy:
				if proxy, ok := snapshot.Proxy(hop.ID); ok {
					record(proxy.Host, proxy.Port)
				}
			}
		}
	}
	for _, proxy := range snapshot.Proxies {
		if proxy.UpstreamRouteID != "" {
			record(proxy.Host, proxy.Port)
		}
	}
	serverPaths := make(map[string][]route.ExpandedHop, len(snapshot.Servers))
	for _, server := range snapshot.Servers {
		if server.UpstreamRouteID != "" {
			record(server.Host, server.Port)
		}
		if hops, _, err := route.ExpandServer(server.ID, snapshot); err == nil {
			serverPaths[server.ID] = hops
		}
	}
	blocked := map[string]bool{}
	for id, hops := range serverPaths {
		server, _ := snapshot.Server(id)
		// An entry route or an explicitly saved automatic connection chooses
		// this server's path. Keep the guard for legacy implicit direct paths.
		if server.UpstreamRouteID == "" && server.AutoConnect == nil && downstream[strings.ToLower(hops[0].Address)] {
			blocked[id] = true
		}
	}
	return blocked
}

func (d *desktopApp) serverAutoConnectReason(server route.Server, blocked map[string]bool) string {
	if blocked[server.ID] {
		return "旧配置的自动直连已暂停：此地址也用于链路下游。请确认入口链后重新保存自动连接选项。"
	}
	if _, _, err := route.ExpandServer(server.ID, d.routeSnapshot()); err != nil {
		return "自动连接等待配置修正：" + err.Error()
	}
	if !d.serverPathTrusted(server.ID) {
		return "自动连接等待主机密钥信任，请先手动连接并核验指纹。"
	}
	return ""
}

// Called while autoStartMu is held. A started task belongs to its session's
// retry loop. Only tasks that have not started are reconsidered after edits.
func (d *desktopApp) startAutoConnectServers(blocked map[string]bool) {
	for _, server := range d.store.Servers() {
		key := d.serverSessionKey(server.ID)
		if !server.AutoConnectEnabled() || d.autoStarted[key] || d.serverStoppedFlag(server.ID) {
			continue
		}
		if _, exists := d.serverOwnStatus(server.ID); exists {
			d.autoStarted[key] = true
			continue
		}
		if reason := d.serverAutoConnectReason(server, blocked); reason != "" {
			log.Printf("server auto-connect skipped (%s): %s", server.ID, reason)
			continue
		}
		if err := d.startServer(server.ID); err != nil {
			log.Printf("server auto-connect %s: %v", server.ID, err)
			continue
		}
		d.autoStarted[key] = true
	}
}

// stopAllServers releases every server's own session. It is used by the global
// stop-all action and never cascades into browser or forward sessions.
func (d *desktopApp) stopAllServers() {
	if d.routeManager == nil || d.store == nil {
		return
	}
	d.serverCtlMu.Lock()
	for _, server := range d.store.Servers() {
		d.routeManager.Release(d.serverSessionKey(server.ID))
		d.routeManager.SetServerDisabled(server.ID, true)
		d.setServerStopped(server.ID, true)
	}
	d.serverCtlMu.Unlock()
	d.emitServerList()
}

func (d *desktopApp) onServerConnect(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("server:connect-error", "", "服务器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	serverID := stringValue(m["id"])
	if d.store == nil {
		d.emitRuntimeError("server:connect-error", requestID, "加密配置尚未解锁")
		return
	}
	if err := d.startServer(serverID); err != nil {
		d.emitRuntimeError("server:connect-error", requestID, err.Error())
		return
	}
	if d.app != nil {
		d.app.Event.Emit("server:connected", map[string]any{"requestId": requestID, "id": serverID})
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) onServerStop(event *application.CustomEvent) {
	m, ok := eventMap(event.Data)
	if !ok {
		d.emitRuntimeError("server:stop-error", "", "服务器参数无效")
		return
	}
	requestID := stringValue(m["requestId"])
	serverID := stringValue(m["id"])
	d.stopServer(serverID)
	if d.app != nil {
		d.app.Event.Emit("server:stopped", map[string]any{"requestId": requestID, "id": serverID})
	}
	d.emitRuntimeLists()
}
