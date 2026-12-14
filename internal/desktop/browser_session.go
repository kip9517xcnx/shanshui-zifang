package desktop

import (
	"log"
	"net/url"
	"slices"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

// updateTunnelSession records tabs left open for the next browser session.
func (d *desktopApp) updateTunnelSession(tunnelID string, tabs []browserprotocol.TabSnapshot) {
	if d.session == nil || tunnelID == "" {
		return
	}
	browser, _ := d.browserByID(tunnelID)
	if browser.EffectiveSessionRestoreMode() == route.SessionRestoreNever {
		d.clearTunnelSession(tunnelID)
		return
	}
	out := make([]browsersession.Tab, 0, len(tabs))
	for _, tab := range tabs {
		if tab.URL == "" || !tab.KeepLogin && !browser.RestoreTemporaryTabs {
			continue
		}
		out = append(out, browsersession.Tab{
			TunnelID: tunnelID, TunnelName: browser.Name,
			SiteID: tab.SiteID, SiteName: tab.Name, URL: tab.URL, KeepLogin: tab.KeepLogin,
		})
	}
	var err error
	if len(out) == 0 {
		err = d.session.ClearTunnel(tunnelID)
	} else {
		err = d.session.SetTunnelTabs(tunnelID, out)
	}
	if err != nil {
		log.Printf("persist tunnel session %s: %v", tunnelID, err)
	}
}

// Enforce the per-browser choice at the storage boundary, including old snapshots.
// The caller holds browserMu during live updates so a late event cannot undo it.
func (d *desktopApp) pruneBrowserSession(browser route.Browser) error {
	if d.session == nil {
		return nil
	}
	if browser.EffectiveSessionRestoreMode() == route.SessionRestoreNever {
		return d.session.ClearTunnel(browser.ID)
	}
	if browser.RestoreTemporaryTabs {
		return nil
	}
	return d.session.RemoveTemporaryTabs(browser.ID)
}

// advanceBrowserStartupLocked runs once after the live route is ready. The
// explicit site requests wait until the previous session has been resolved.
func (d *desktopApp) advanceBrowserStartupLocked(slot *browserHostSlot, status string) error {
	startup := slot.startup
	if startup == nil || len(startup.promptTabs) > 0 || (status != "connected" && status != "local") {
		return nil
	}
	browserID := slot.browserID
	browser, _ := d.browserByID(browserID)
	if d.session != nil && d.session.Dirty(browserID) {
		if err := d.pruneBrowserSession(browser); err != nil {
			return err
		}
		tabs := d.session.Tabs(browserID)
		if len(tabs) > 0 {
			switch browser.EffectiveSessionRestoreMode() {
			case route.SessionRestoreAlways:
				d.restoreTunnelSession(slot, tabs)
			case route.SessionRestoreNever:
				d.clearTunnelSession(browserID)
			default:
				if err := d.browserIOLocked(func() error { return slot.host.ShowSessionPrompt(browserID, len(tabs)) }); err != nil {
					return err
				}
				startup.promptTabs = tabs
				return nil
			}
		}
	}
	slot.startup = nil
	return d.openBrowserRequestsLocked(slot, startup.requests)
}

func (d *desktopApp) watchBrowserSessionChoices(host *browserclient.Host) {
	for choice := range host.SessionChoices() {
		d.applySessionChoice(host, choice)
	}
}

func (d *desktopApp) applySessionChoice(host *browserclient.Host, choice browserclient.SessionChoice) {
	unlock := d.lockExistingBrowser(d.hostKeyForTunnel(choice.TunnelID))
	if unlock == nil {
		return
	}
	defer unlock()
	key, open := d.browserTunnelHost[choice.TunnelID]
	slot := d.browserHosts[key]
	if !open || slot == nil || slot.host != host || slot.startup == nil || len(slot.startup.promptTabs) == 0 {
		return
	}
	startup := slot.startup
	slot.startup = nil
	if choice.Remember {
		d.rememberSessionChoice(choice)
	}
	if choice.Restore {
		// The user can change the retention policy while this prompt is open.
		d.restoreTunnelSession(slot, d.session.Tabs(choice.TunnelID))
	} else {
		d.clearTunnelSession(choice.TunnelID)
	}
	if err := d.browserIOLocked(func() error { return host.FinishSessionPrompt(choice.TunnelID) }); err != nil {
		log.Printf("finish tunnel session prompt %s: %v", choice.TunnelID, err)
		return
	}
	if err := d.openBrowserRequestsLocked(slot, startup.requests); err != nil {
		d.emitBrowserError(err.Error())
	}
}

func (d *desktopApp) rememberSessionChoice(choice browserclient.SessionChoice) {
	if d.store == nil {
		return
	}
	browser, ok := d.browserByID(choice.TunnelID)
	if !ok {
		return
	}
	if choice.Restore {
		browser.SessionRestoreMode = route.SessionRestoreAlways
	} else {
		browser.SessionRestoreMode = route.SessionRestoreNever
		browser.RestoreTemporaryTabs = false
	}
	if err := d.store.PutBrowser(browser); err != nil {
		log.Printf("save browser session preference %s: %v", choice.TunnelID, err)
		return
	}
	d.emitRuntimeLists()
}

func (d *desktopApp) clearTunnelSession(browserID string) {
	if d.session != nil {
		if err := d.session.ClearTunnel(browserID); err != nil {
			log.Printf("clear tunnel session %s: %v", browserID, err)
		}
	}
}

// restoreTunnelSession filters the previous session and sends it as one batch.
func (d *desktopApp) restoreTunnelSession(slot *browserHostSlot, tabs []browsersession.Tab) {
	id := slot.browserID
	restore := make([]browserprotocol.RestoreTab, 0, len(tabs))
	browser, _ := d.browserByID(id)
	if browser.EffectiveSessionRestoreMode() == route.SessionRestoreNever {
		d.clearTunnelSession(id)
		return
	}
	kept := make([]browsersession.Tab, 0, len(tabs))
	for _, tab := range tabs {
		if !d.sessionTabAllowed(id, tab.URL) {
			log.Printf("tunnel session skipped an invalid tab: browser=%q", id)
			continue
		}
		opts := d.restoredTabOptions(id, tab)
		if !opts.KeepLogin && !browser.RestoreTemporaryTabs {
			continue
		}
		tab.KeepLogin, tab.SiteID = opts.KeepLogin, opts.SiteID
		kept = append(kept, tab)
		restore = append(restore, browserprotocol.RestoreTab{
			TabSnapshot:      browserprotocol.TabSnapshot{SiteID: opts.SiteID, Name: tab.SiteName, URL: tab.URL, KeepLogin: opts.KeepLogin},
			PermissionOrigin: opts.PermissionOrigin,
			Permissions:      opts.Permissions, AllowWebRTC: opts.AllowWebRTC,
		})
	}
	if len(restore) == 0 {
		d.clearTunnelSession(id)
		return
	}
	// A close during restoration is matched by name, URL AND identity. Correct
	// old snapshots before the first tab can be closed, not after the batch.
	if !slices.Equal(kept, tabs) && d.session != nil {
		if err := d.session.SetTunnelTabs(id, kept); err != nil {
			d.emitBrowserError("恢复记录未能更新：" + err.Error())
			return
		}
	}
	if err := d.browserIOLocked(func() error { return slot.host.RestoreTunnelTabs(id, restore) }); err != nil {
		log.Printf("restore tunnel session %s: %v", id, err)
		d.emitBrowserError("未能提交标签恢复请求，已保留记录。请重新打开浏览器。")
	}
}

func (d *desktopApp) sessionTabOptions(tunnelID string, keepLogin bool) browserclient.TabOptions {
	opts := d.browserTabOptions(tunnelID)
	opts.KeepLogin = keepLogin
	return opts
}

func (d *desktopApp) restoredTabOptions(tunnelID string, tab browsersession.Tab) browserclient.TabOptions {
	opts := d.sessionTabOptions(tunnelID, tab.KeepLogin)
	opts.SiteID = tab.SiteID // A deleted preset must not become an ambiguous legacy tab next launch.
	if d.store == nil {
		return opts
	}
	matches := slices.DeleteFunc(d.store.Sites(), func(site profile.Site) bool {
		if profile.SiteBrowserID(site) != tunnelID {
			return true
		}
		if tab.SiteID != "" {
			return site.ID != tab.SiteID
		}
		return site.Name != tab.SiteName
	})
	if slices.ContainsFunc(matches, func(site profile.Site) bool { return site.URL == tab.URL }) {
		matches = slices.DeleteFunc(matches, func(site profile.Site) bool { return site.URL != tab.URL })
	}
	if len(matches) == 1 {
		opts.SiteID, opts.PermissionOrigin = matches[0].ID, presetOrigin(matches[0].URL)
	}
	for i, site := range matches {
		settings := d.browserSiteSettings(site)
		// Older home presets could record a temporary identity as persistent. Never
		// promote an originally private tab, even if the preset now keeps logins.
		opts.KeepLogin = opts.KeepLogin && settings.KeepLogin
		if i == 0 && opts.SiteID != "" {
			opts.Permissions, opts.AllowWebRTC = settings.Permissions, settings.AllowWebRTC
		}
		// An ambiguous legacy tab has no identity for future revocation. Keep
		// its most private login mode but do not assign a preset grant.
	}
	return opts
}

func presetOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return browserpolicy.Origin(u)
}

// sessionTabAllowed keeps restored URLs inside the current tunnel's reachable
// set: configured local origins or the tunnel whitelist/bookmarks.
func (d *desktopApp) sessionTabAllowed(tunnelID, rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	if browserpolicy.IsLoopback(u.Hostname()) {
		origins := d.browserLocalOrigins(tunnelID, d.browserForwardOrigins(tunnelID))
		return slices.Contains(origins, browserpolicy.Origin(u))
	}
	// A browser with the domain whitelist switched off may restore any external
	// tab, but never a literal local target.
	if browser, ok := d.browserByID(tunnelID); ok && browser.DomainWhitelistOff() {
		return !browserpolicy.IsLocalTarget(u.Hostname())
	}
	for _, host := range d.browserAllowedHosts(tunnelID) {
		if browserpolicy.NewRule(host).Allows(u.Hostname()) {
			return true
		}
	}
	return false
}

func (d *desktopApp) tunnelExists(tunnelID string) bool {
	return d.browserExists(tunnelID)
}
