//go:build windows

package browserhost

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

type standaloneTabView struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	URL       string `json:"url,omitempty"`
	Context   string `json:"context,omitempty"`
	Home      bool   `json:"home,omitempty"`
	Web       bool   `json:"web,omitempty"`
	Loading   bool   `json:"loading,omitempty"`
	Favicon   string `json:"favicon,omitempty"`
	CanReload bool   `json:"canReload,omitempty"`
	WebRTC    bool   `json:"webRTC,omitempty"`
}

func (b *standaloneBrowser) publish() error {
	t := b.active
	if t == nil {
		return nil
	}
	panel := t.panel
	switch {
	case !b.ready():
		panel = standalonePanel{Kind: "waiting", Message: tunnelStatusLabel(b.status)}
	case b.restoreCount > 0:
		panel = standalonePanel{Kind: "restore", Count: b.restoreCount}
	case panel.Kind == "" && !t.home && t.entry != "" && t.url == "":
		panel = standalonePanel{Kind: "loading"}
	case panel.Kind == "" && (t.home || t.url == ""):
		panel = standalonePanel{Kind: "home"}
	}
	rows := make([]standaloneTabView, 0, len(b.tabs))
	for _, tab := range b.tabs {
		rows = append(rows, tab.view(t.profile, b.ready()))
	}
	appearance := (&TunnelWindow{dark: themeIsDark(b.theme), status: b.status}).navigationAppearance()
	notice := noticeText(b.status)
	if notice == "" {
		notice = b.notice
	}
	model := map[string]any{
		"name": b.name, "active": t.id, "ready": b.ready() && b.restoreCount == 0, "tabs": rows,
		"status": appearance.Status, "dark": appearance.Dark, "color": appearance.Color, "panel": panel,
		"notice": notice, "blocked": b.engine.BlockedCount(),
	}
	// Prime only the window that owns Home, and send directory changes once.
	// Other profiles receive the directory only when displaying their own blank page.
	localHome := len(b.tabs) > 0 && b.tabs[0].home && b.tabs[0].profile == t.profile
	if len(b.failedRestore) > 0 {
		model["restoreFailureCount"] = len(b.failedRestore)
		if localHome && t.home {
			model["restoreFailures"] = b.failedRestore
		}
	}
	sendHome := localHome && !t.profile.homeSent || !localHome && panel.Kind == "home"
	if sendHome {
		model["home"] = b.policy.Home
	}
	// The IPC wait can drain more requests and dirty the next update.
	b.dirty = false
	if err := b.call(t.profile, "standalone.update", model, nil); err != nil {
		b.dirty = true
		return err
	}
	if localHome && sendHome {
		t.profile.homeSent = true
	}
	return nil
}

func (b *standaloneBrowser) setPermissions(t *standaloneTab, origin string, values []string, webRTC bool) (bool, error) {
	if origin != t.permissionOrigin {
		values = nil
		webRTC = false
	}
	allowed := permissionSet(values)
	ctx, cancel := context.WithTimeout(b.ctx, 4*time.Second)
	defer cancel()
	activePeers, err := t.profile.session.SetPermissions(ctx, t.context, t.permissionOrigin, allowed, webRTC)
	if err != nil {
		// A live document may still have an old grant. Do not keep its profile
		// running when Gecko cannot acknowledge the new permission boundary.
		t.profile.session.Close()
		return false, err
	}
	t.allowed, t.webRTC = allowed, webRTC
	b.dirty = true
	return activePeers, nil
}

func (b *standaloneBrowser) newTab(name, entry string, o PageOptions, home bool) (*standaloneTab, error) {
	if entry != "" && !isNavigableTabURL(entry) {
		return nil, errors.New("站点地址必须使用 HTTP 或 HTTPS")
	}
	seed := o.PolicyURL
	if seed == "" {
		seed = entry
	}
	if seed == "" {
		seed = addressPolicyOrigin
	}
	policy, err := NewNavigationPolicyWithHosts(seed, b.policy.AllowHosts)
	if err != nil {
		return nil, err
	}
	policy.SetLocalOrigins(b.policy.LocalOrigins)
	policy.SetAllowAll(b.policy.AllowExternal && b.policy.DisableDomainWhitelist)
	origin := o.PermissionOrigin
	if origin == "" {
		origin = policy.Origin()
	}
	profileSite := o.SiteID
	if profileSite == "" {
		profileSite = name
	}
	key := mullvadProfileKey(profileSite, o.KeepLogin)
	p := b.profiles[key]
	fresh := p == nil
	if fresh {
		dir := filepath.Join(b.engine.mullvadDataDir, key)
		if !o.KeepLogin {
			// Never reopen an unclean private profile after a power loss.
			if err := os.MkdirAll(b.engine.mullvadDataDir, 0700); err != nil {
				return nil, err
			}
			dir, err = os.MkdirTemp(b.engine.mullvadDataDir, key+"-")
			if err != nil {
				return nil, err
			}
		}
		ctx, cancel := context.WithTimeout(b.ctx, 48*time.Second)
		s, err := mullvad.Start(ctx, mullvad.Options{Standalone: true, InstanceID: b.id, TaskbarID: taskbarAppID(b.id), EventWake: b.wake, Executable: b.engine.mullvadExecutable, ProfileDir: dir, ProxyAddr: b.engine.mullvadProxyAddr, KeepLogin: o.KeepLogin, Shortcuts: mullvadShortcutBindings(), TimeZone: b.zone})
		cancel()
		if err != nil {
			if !o.KeepLogin {
				_ = os.RemoveAll(dir)
			}
			return nil, err
		}
		p = &standaloneProfile{session: s, key: key}
		p.smallIcon, p.largeIcon = applyTaskbarIcons(s.WindowHandle(), b.id, b.name)
		if !o.KeepLogin {
			p.tempDir = dir
		}
		b.profiles[key] = p
		s.SetPump(b.drainRequests)
		if home {
			if err := mullvad.CleanupPrivateProfiles(b.engine.mullvadDataDir, b.id); err != nil {
				delete(b.profiles, key)
				p.close()
				return nil, err
			}
		}
	}
	id := p.session.ActiveContext()
	if !fresh {
		var created struct{ Context string }
		if err := b.call(p, "tab.create", nil, &created); err != nil {
			return nil, err
		}
		id = created.Context
	}
	cancelTab := func() {
		if fresh {
			delete(b.profiles, key)
			p.close()
		} else {
			if err := b.call(p, "tab.close", map[string]string{"context": id}, nil); err != nil {
				p.session.Close()
			}
		}
	}
	if id == "" {
		cancelTab()
		return nil, errors.New("浏览器未分配新标签")
	}
	b.next++
	t := &standaloneTab{id: "t" + strconv.FormatUint(b.next, 10), name: name, entry: entry, profile: p, context: id, siteID: o.SiteID, permissionOrigin: origin, webRTC: o.AllowWebRTC, keep: o.KeepLogin, home: home, policy: policy, allowExternal: b.policy.AllowExternal, method: "GET"}
	if _, err := b.setPermissions(t, origin, o.Permissions, o.AllowWebRTC); err != nil {
		cancelTab()
		return nil, err
	}
	if err := b.call(p, "tab.bind", map[string]any{"context": id}, nil); err != nil {
		cancelTab()
		return nil, err
	}
	b.tabs = append(b.tabs, t)
	b.dirty = true
	return t, nil
}

func (p *standaloneProfile) close() {
	p.session.Close()
	p.cleanup()
}

func (p *standaloneProfile) cleanup() {
	destroyTaskbarIcon(p.smallIcon)
	destroyTaskbarIcon(p.largeIcon)
	if p.tempDir != "" {
		_ = os.RemoveAll(p.tempDir)
	}
}

func (b *standaloneBrowser) selectTab(t *standaloneTab) error {
	previous := b.active
	b.next++
	ctx, cancel := context.WithTimeout(b.ctx, 4*time.Second)
	defer cancel()
	if err := t.profile.session.SelectContext(ctx, mullvad.TabSelection{Context: t.context, Epoch: b.next, FocusContent: !t.home}); err != nil {
		return err
	}
	if previous != nil && previous.profile != t.profile {
		b.readPlacement()
	}
	b.active = t
	b.dirty = true
	if err := b.publish(); err != nil {
		b.active = previous
		return err
	}
	if b.visible && (previous == nil || previous.profile != t.profile) {
		if b.placement != nil && b.placement.Width > 0 {
			x := normalizeWindowBounds(windowBounds{X: b.placement.X, Y: b.placement.Y, Width: b.placement.Width, Height: b.placement.Height, Maximized: b.placement.Maximized})
			setWindowPos(t.profile.session.WindowHandle(), x.X, x.Y, x.Width, x.Height)
		}
		if err := t.profile.session.PresentWindow(); err != nil {
			b.active = previous
			return err
		}
		if previous != nil && previous.profile != t.profile {
			previous.profile.session.HideWindow()
		}
		if b.placement != nil && b.placement.Maximized {
			procShowWindow.Call(t.profile.session.WindowHandle(), swMaximize)
		}
	}
	b.state(t)
	return nil
}

func (b *standaloneBrowser) openTab(name, entry string, o PageOptions, reuse bool) error {
	if name == "" || entry == "" {
		return errors.New("缺少站点名称或网址")
	}
	if reuse {
		for _, t := range b.tabs {
			if !t.home && t.siteID == o.SiteID && t.name == name && t.entry == entry && t.keep == o.KeepLogin && t.webRTC == o.AllowWebRTC {
				if err := b.selectTab(t); err != nil {
					return err
				}
				if t.url != entry {
					return b.navigate(t, entry)
				}
				return nil
			}
		}
	}
	t, err := b.newTab(name, entry, o, false)
	if err != nil {
		return err
	}
	if err = b.selectTab(t); err != nil {
		_ = b.closeTab(t, false)
		return err
	}
	return b.navigate(t, entry)
}

func (b *standaloneBrowser) closeTab(t *standaloneTab, alreadyClosed bool) error {
	i := slices.Index(b.tabs, t)
	if i < 0 || t.home {
		return nil
	}
	if b.active == t {
		neighbor := i + 1
		if neighbor == len(b.tabs) {
			neighbor = i - 1
		}
		if err := b.selectTab(b.tabs[neighbor]); err != nil {
			return err
		}
	}
	return b.closeTabs([]*standaloneTab{t}, alreadyClosed)
}

// Prefer the address painted by an authorization or failure panel, followed by
// the in-flight destination. A completed page keeps its committed address.
func (t *standaloneTab) displayAddress() string {
	if t.loading && t.panel.Kind == "" && isNavigableTabURL(t.requested) {
		return t.requested
	}
	for _, address := range []string{t.panel.URL, t.url, t.entry} {
		if isNavigableTabURL(address) {
			return address
		}
	}
	return ""
}

// The saved preset name identifies site settings; a restored tab may now be
// visiting a different site. Use only the visible destination and its document.
func (t *standaloneTab) view(profile *standaloneProfile, ready bool) standaloneTabView {
	row := standaloneTabView{
		ID: t.id, Title: "新标签页", URL: t.displayAddress(), Home: t.home,
		Loading: t.loading, CanReload: t.canReload(), WebRTC: t.webRTC,
	}
	if row.URL != "" {
		row.Title = addressTabName(row.URL)
		if row.URL == t.url && t.panel.Kind == "" {
			if title := strings.TrimSpace(t.title); title != "" {
				row.Title = title
			}
			row.Favicon = t.favicon
		}
	}
	if t.profile == profile {
		row.Context = t.context
		row.Web = ready && t.panel.Kind == "" && t.url != "" && !t.home
	}
	return row
}

func (t *standaloneTab) canReload() bool {
	if t.home {
		return false
	}
	if t.panel.Kind != "" {
		return t.panel.CanRetry
	}
	return t.url != ""
}

func (b *standaloneBrowser) duplicateTab(source *standaloneTab) error {
	index := slices.Index(b.tabs, source)
	if index < 0 || source.home {
		return nil
	}
	address := source.displayAddress()
	o := PageOptions{
		PolicyURL: source.policy.Origin(), SiteID: source.siteID, KeepLogin: source.keep,
		PermissionOrigin: source.permissionOrigin, Permissions: standalonePermissions(source), AllowWebRTC: source.webRTC,
	}
	duplicate, err := b.newTab(source.name, address, o, false)
	if err != nil {
		return err
	}
	// Each tab owns its grants. Copy the effective source policy without
	// sharing a mutex, mutable rules or the one-use navigation approval.
	source.policy.mu.RLock()
	duplicate.policy = &NavigationPolicy{
		origin: source.policy.origin, rules: slices.Clone(source.policy.rules),
		localOrigins: maps.Clone(source.policy.localOrigins), allowAll: source.policy.allowAll,
	}
	source.policy.mu.RUnlock()
	duplicate.allowExternal = source.allowExternal
	b.tabs = slices.Insert(b.tabs[:len(b.tabs)-1], index+1, duplicate)
	if err := b.selectTab(duplicate); err != nil {
		_ = b.closeTab(duplicate, false)
		return err
	}
	if address == "" {
		b.snapshot()
		return b.call(duplicate.profile, "chrome.focusAddress", map[string]string{"context": duplicate.context}, nil)
	}
	if source.panel.Kind == "blocked" || (source.panel.Kind == "error" && !source.panel.CanRetry) {
		duplicate.panel = source.panel
		b.dirty = true
		b.snapshot()
		return nil
	}
	return b.navigate(duplicate, address)
}

func (b *standaloneBrowser) closeSiblingTabs(target *standaloneTab, rightOnly bool) error {
	index := slices.Index(b.tabs, target)
	if index < 0 || target.home {
		return nil
	}
	var removed []*standaloneTab
	for i, tab := range b.tabs {
		if !tab.home && tab != target && (!rightOnly || i > index) {
			removed = append(removed, tab)
		}
	}
	if len(removed) == 0 {
		return nil
	}
	if b.active != target {
		if err := b.selectTab(target); err != nil {
			return err
		}
	}
	return b.closeTabs(removed, false)
}

// Select the survivor before entering this function. Remove all logical rows
// and save one snapshot before Gecko teardown can dispatch nested events.
func (b *standaloneBrowser) closeTabs(removed []*standaloneTab, alreadyClosed bool) error {
	closing := make(map[*standaloneTab]bool, len(removed))
	for _, tab := range removed {
		closing[tab] = true
	}
	b.tabs = slices.DeleteFunc(b.tabs, func(tab *standaloneTab) bool { return closing[tab] })
	openSites := make(map[string]bool, len(b.tabs))
	remainingProfiles := make(map[*standaloneProfile]bool)
	for _, tab := range b.tabs {
		if !tab.home {
			openSites[browserprotocol.SiteKey(tab.siteID, tab.name)] = true
		}
		remainingProfiles[tab.profile] = true
	}
	for _, tab := range removed {
		b.emit(controlEvent{
			Event: "tab-closed", TabID: tab.id, TabName: tab.name, SiteID: &tab.siteID,
			SiteStillOpen: openSites[browserprotocol.SiteKey(tab.siteID, tab.name)],
		})
	}
	b.snapshot()
	b.dirty = true
	closingProfiles := make(map[*standaloneProfile]bool)
	var sessions []*mullvad.Session
	var closeErr error
	for _, tab := range removed {
		p := tab.profile
		if closingProfiles[p] {
			continue
		}
		if !remainingProfiles[p] {
			delete(b.profiles, p.key)
			closingProfiles[p] = true
			sessions = append(sessions, p.session)
		} else if !alreadyClosed {
			if err := b.call(p, "tab.close", map[string]string{"context": tab.context}, nil); err != nil {
				// A failed acknowledgement must not leave an uncontrolled
				// window alive. Retained rows remain available for restoration.
				closingProfiles[p] = true
				sessions = append(sessions, p.session)
				closeErr = errors.Join(closeErr, err)
			}
		}
	}
	mullvad.CloseSessions(sessions, b.drainRequests)
	for p := range closingProfiles {
		if !remainingProfiles[p] {
			p.cleanup()
		}
	}
	return closeErr
}

func (b *standaloneBrowser) restore(rows []browserprotocol.RestoreTab) error {
	if b.active == nil || !b.ready() {
		return errors.New("浏览器尚未就绪")
	}
	if !b.restoreAccepted {
		b.pendingRestore = slices.Clone(rows)
		b.restoreAccepted = true
	}
	b.restoreCount = 0
	b.dirty = true
	b.notify()
	return nil
}

// Restore one tab per turn. Command replies, close actions and network policy
// checks can run between tabs. Pending and failed entries stay in snapshots.
func (b *standaloneBrowser) restoreNext() {
	r := b.pendingRestore[0]
	b.pendingRestore = b.pendingRestore[1:]
	seed := r.PermissionOrigin
	if seed == "" {
		seed = addressPolicyOrigin
	}
	b.restoring = true
	oldCount := len(b.tabs)
	err := b.openTab(r.Name, r.URL, PageOptions{PolicyURL: seed, SiteID: r.SiteID, PermissionOrigin: r.PermissionOrigin, KeepLogin: r.KeepLogin, Permissions: r.Permissions, AllowWebRTC: r.AllowWebRTC}, false)
	b.restoring = false
	// An existing tab already owns its navigation error panel and retry action.
	if err != nil && len(b.tabs) == oldCount {
		b.next++
		b.failedRestore = append(b.failedRestore, restoreFailure{
			ID: "r" + strconv.FormatUint(b.next, 10), Address: restoreAddress(r.URL),
			Reason: restoreFailureReason(r, err), saved: r,
		})
	}
	b.dirty = true
	b.snapshot()
}
