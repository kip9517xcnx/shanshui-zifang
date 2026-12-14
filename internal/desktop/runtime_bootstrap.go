package desktop

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/forwardgroup"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"github.com/shanshuiapi/shanshui-zifang/internal/torruntime"
)

// initRouteRuntime runs the one-time route migration and builds the new
// managers. It is called from attachStore after the encrypted store is
// available (including after a portable unlock).
func (d *desktopApp) initRouteRuntime(store *profile.Store) {
	if store == nil {
		return
	}
	d.wallet.setRoutes(nil)
	if d.routeManager != nil {
		d.routeManager.CloseAll()
	}
	report, err := store.MigrateRoutes()
	if err != nil {
		log.Printf("route migration: %v", err)
	} else if report.Migrated {
		d.migrationReport = report
		d.migrationReported = false
		log.Printf("route migration: profiles=%d servers=%d proxies=%d routes=%d forwards=%d browsers=%d warnings=%d",
			report.Profiles, report.Servers, report.Proxies, report.Routes, report.Forwards, report.Browsers, len(report.Warnings))
		for _, warning := range report.Warnings {
			log.Printf("route migration warning: %s", warning)
		}
	}
	if err == nil {
		if err := store.ClearDeletedBrowserSessions(d.clearDeletedBrowser); err != nil {
			log.Printf("clean deleted browser sessions: %v", err)
		}
		for _, browser := range store.Browsers() {
			if dir := d.browserProfileRoot(browser.ID); dir != "" {
				if err := mullvad.ResolveProfileRemoval(dir, browser.ID, false); err != nil {
					log.Printf("restore browser directory: %v", err)
				}
			}
			if err := d.pruneBrowserSession(browser); err != nil {
				log.Printf("clean browser session: %v", err)
			}
		}
		if !report.Migrated {
			if err := store.Flush(); err != nil {
				log.Printf("route migration flush: %v", err)
			}
		}
	}
	d.sshauth = sshauth.New(store)
	d.routeManager = route.NewManager(d.sshauth)
	d.routeManager.SetTorStarter(func(ctx context.Context, key string, base chain.Dialer, temporary bool, progress func(int, string)) (route.TorClient, error) {
		client, err := torruntime.Start(ctx, d.torDirectory, d.torStateRoot, key, base, temporary, progress)
		if err != nil {
			return nil, err
		}
		return client, nil
	})
	d.routeManager.SetKeepAlive(d.settings.EffectiveKeepAliveSeconds())
	d.routeManager.SetSnapshot(d.routeSnapshot())
	d.wallet.setRoutes(d.routeManager)
	if d.forwards == nil {
		d.forwards = forwardgroup.New(d.routeManager)
	} else {
		d.forwards.SetProvider(d.routeManager)
	}
	if err := d.forwards.SetRules(store.ForwardRules()); err != nil {
		log.Printf("forward rules init: %v", err)
	}
	d.runtimeMu.Lock()
	d.hostKeyPending = map[string]string{}
	d.runtimeMu.Unlock()
	d.hostKeyLoopOnce.Do(func() { go d.hostKeyPendingLoop() })
	d.emitRuntimeLists()
	if d.uiReady {
		d.emitMigrationReport()
	}
}

func (d *desktopApp) emitMigrationReport() {
	if d.app == nil || !d.migrationReport.Migrated || d.migrationReported {
		return
	}
	d.migrationReported = true
	d.app.Event.Emit("migration:report", d.migrationReport)
}

// hostKeyPendingLoop catches first-use host keys from forward sessions and any
// session that does not have a browser status callback.
func (d *desktopApp) hostKeyPendingLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		d.mu.Lock()
		quitting := d.quitting
		d.mu.Unlock()
		if quitting {
			return
		}
		d.broadcastHostKeyPending()
	}
}

func (d *desktopApp) refreshRouteRuntime() {
	if d.store == nil || d.routeManager == nil {
		return
	}
	d.routeManager.SetSnapshot(d.routeSnapshot())
	if d.forwards != nil {
		if err := d.forwards.SetRules(d.store.ForwardRules()); err != nil {
			log.Printf("forward rules refresh: %v", err)
		}
	}
	if d.uiReady {
		d.startAutoConnect()
	}
}

func (d *desktopApp) emitRuntimeLists() {
	if d.app == nil {
		return
	}
	d.app.Event.Emit("server:list", d.serverViews())
	d.app.Event.Emit("routeproxy:list", d.routeProxyViews())
	d.app.Event.Emit("route:list", d.routeViews())
	d.app.Event.Emit("forward:list", d.forwardViews())
	d.app.Event.Emit("browser:list", d.browserViews())
}

// browserMu serializes the lifetime of the route lease with the controller
// that owns its proxy. A later open can acquire the same session key only
// after the previous owner has released it.
func (d *desktopApp) ensureBrowserRuntimeLocked(browser route.Browser) (*browserruntime.Runtime, error) {
	if rt := d.browserRuntimeByID(browser.ID); rt != nil {
		if rt.Browser().RouteID == browser.RouteID {
			return rt, nil
		}
		d.stopBrowserRuntimeLocked(browser.ID)
	}
	if d.routeManager == nil {
		return nil, fmt.Errorf("链路运行时尚未初始化")
	}
	rt, err := browserruntime.Start(browser, d.routeManager, browserruntime.Options{
		AllowAll: browser.DomainWhitelistOff(),
		OnStatus: func(status route.Status) {
			d.onBrowserRouteStatus(browser.ID, status)
		},
	})
	if err != nil {
		return nil, err
	}
	d.runtimeMu.Lock()
	d.browserRuntimes[browser.ID] = rt
	d.runtimeMu.Unlock()
	return rt, nil
}

func (d *desktopApp) stopBrowserRuntimeLocked(browserID string) {
	d.runtimeMu.Lock()
	rt := d.browserRuntimes[browserID]
	delete(d.browserRuntimes, browserID)
	d.runtimeMu.Unlock()
	if rt != nil {
		rt.Stop()
	}
}

func (d *desktopApp) closeAllBrowserRuntimesLocked() {
	d.runtimeMu.Lock()
	runtimes := d.browserRuntimes
	d.browserRuntimes = map[string]*browserruntime.Runtime{}
	d.runtimeMu.Unlock()
	for _, rt := range runtimes {
		rt.Stop()
	}
}

func (d *desktopApp) onBrowserRouteStatus(browserID string, status route.Status) {
	d.broadcastHostKeyPending()
	wire := d.browserWireStatus(status)
	if d.app != nil {
		d.app.Event.Emit("browser:route-status", map[string]any{
			"browserId": browserID, "state": status.State, "status": wire, "error": status.Error,
			"hops": status.Hops,
		})
		d.emitServerList()
	}
	// Release may deliver the last status while browserMu is held. The
	// controller notification re-reads the current lease after the lock opens.
	go d.syncBrowserRouteStatus(browserID)
	go d.refreshTray()
}

func (d *desktopApp) syncBrowserRouteStatus(browserID string) {
	unlock := d.lockExistingBrowser(d.hostKeyForTunnel(browserID))
	if unlock == nil {
		return
	}
	defer unlock()
	key, open := d.browserTunnelHost[browserID]
	slot := d.browserHosts[key]
	if !open || slot == nil || slot.host == nil || !slot.host.Alive() {
		return
	}
	_, status := d.browserDisplay(browserID)
	if err := d.browserIOLocked(func() error { return slot.host.UpdateTunnelStatus(browserID, status) }); err != nil {
		log.Printf("browser route status update (%s): %v", browserID, err)
		return
	}
	if err := d.advanceBrowserStartupLocked(slot, status); err != nil {
		d.emitBrowserError(err.Error())
	}
}

func (d *desktopApp) browserWireStatus(status route.Status) string {
	switch route.SessionState(status.State) {
	case route.StateIdle:
		return "connecting"
	case route.StateConnecting, route.StateRetrying, route.StateDegraded:
		if status.HasConnected {
			return "retrying"
		}
		return "connecting"
	}
	return d.wireStatus(status.State)
}

func (d *desktopApp) broadcastHostKeyPending() {
	if d.sshauth == nil || d.app == nil {
		return
	}
	pending := d.sshauth.Pending()
	d.runtimeMu.Lock()
	seen := make(map[string]bool, len(pending))
	for _, item := range pending {
		key := item.Address + "\x00" + item.Fingerprint
		seen[key] = true
		if d.hostKeyPending[item.Address] == item.Fingerprint {
			continue
		}
		d.hostKeyPending[item.Address] = item.Fingerprint
		d.app.Event.Emit("server:hostkey", map[string]any{
			"address": item.Address, "fingerprint": item.Fingerprint,
			"serverIds": item.ServerIDs, "createdAt": item.CreatedAt,
		})
	}
	var expired []string
	for address, fingerprint := range d.hostKeyPending {
		if !seen[address+"\x00"+fingerprint] {
			delete(d.hostKeyPending, address)
			expired = append(expired, address)
		}
	}
	d.runtimeMu.Unlock()
	for _, address := range expired {
		d.app.Event.Emit("server:hostkey-resolved", map[string]any{
			"address": address, "accepted": false, "reason": "expired",
		})
	}
}

func (d *desktopApp) clearHostKeyPending(address string) {
	d.runtimeMu.Lock()
	delete(d.hostKeyPending, address)
	d.runtimeMu.Unlock()
}
