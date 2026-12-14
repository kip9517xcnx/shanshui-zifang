//go:build windows

package browserhost

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

// RunStandaloneCommand is the browser-only command line used by both Windows
// entry points. Reject an unscoped invocation before opening any profile.
func RunStandaloneCommand(args []string, in io.Reader, out, stderr io.Writer) int {
	if len(args) != 2 || args[0] != "--instance" || args[1] == "" {
		fmt.Fprintln(stderr, "请在山水·子房中选择浏览器并打开。")
		return 2
	}
	if err := RunStandaloneControl(context.Background(), args[1], in, out); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}

// A process has one immutable browser ID. Even a local-only browser gets its
// own control pipe, on-disk root and Gecko sessions. No WebView is initialized.
func RunStandaloneControl(ctx context.Context, browserID string, in io.Reader, out io.Writer) error {
	if browserID == "" {
		return errors.New("缺少浏览器实例 ID")
	}
	dir := os.Getenv("SHANSHUI_BROWSERHOST_DATA")
	if !filepath.IsAbs(dir) {
		return errors.New("缺少浏览器实例的独立资料目录")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	if appID := os.Getenv("SHANSHUI_BROWSERHOST_TASKBAR_ID"); appID != "" {
		setTaskbarIdentity(appID)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	b := &standaloneBrowser{id: browserID, ctx: ctx, out: out, visible: os.Getenv("SHANSHUI_BROWSERHOST_VISIBLE") == "true", profiles: make(map[string]*standaloneProfile), wake: make(chan struct{}, 1)}
	if err := b.engine.enableMullvad(exe, dir); err != nil {
		writeControl(out, controlEvent{Event: "error", Error: err.Error()})
		return err
	}
	defer b.engine.mullvadRejectProxy.Close()
	b.routeGate, err = browserproxy.NewRouteGate(b.engine.mullvadProxyAddr)
	if err != nil {
		return err
	}
	defer b.routeGate.Close()
	b.engine.mullvadProxyAddr = b.routeGate.Addr()
	defer b.releaseProfiles()
	commands := make(chan controlCommand)
	errorsCh := make(chan error, 1)
	go readControlCommands(in, commands, errorsCh)
	writeControl(out, controlEvent{Event: "ready"})
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errorsCh:
			return err
		case cmd, ok := <-commands:
			if !ok {
				return nil
			}
			reply, err := b.command(cmd)
			reply.ID = cmd.ID
			if err != nil {
				reply.Error = err.Error()
			}
			writeControl(out, reply)
			if cmd.Cmd == "shutdown" && err == nil {
				return nil
			}
			if b.dirty {
				b.notify()
			}
		case <-b.wake:
			if err := b.poll(); err != nil {
				return err
			}
		case <-tick.C:
			if err := b.poll(); err != nil {
				return err
			}
		}
	}
}

type standaloneBrowser struct {
	id, name, status, theme, zone    string
	ctx                              context.Context
	out                              io.Writer
	visible, dirty, restoring        bool
	drainingRequests                 bool
	sessionRecorded, restoreAccepted bool
	wake                             chan struct{}
	pendingRestore                   []browserprotocol.RestoreTab
	failedRestore                    []restoreFailure
	engine                           Host // shared endpoint discovery and reject-only local proxy; no environment/controllers
	policy                           PageOptions
	profiles                         map[string]*standaloneProfile
	routeGate                        *browserproxy.RouteGate
	tabs                             []*standaloneTab
	active                           *standaloneTab
	next                             uint64
	restoreCount                     int
	notice                           string
	placement                        *browserprotocol.WindowPlacement
	nextPlacement                    time.Time
}

type standaloneProfile struct {
	session              *mullvad.Session
	key, tempDir         string
	smallIcon, largeIcon uintptr // Owned until this profile's Gecko window closes.
	homeSent             bool    // This Gecko window has the current directory for instant Home selection.
}

type standaloneTab struct {
	id, name, siteID, entry, url, title, method, navigation, requested string
	favicon                                                            string
	profile                                                            *standaloneProfile
	context                                                            string
	keep, home, loading, canBack, canForward                           bool
	allowExternal, webRTC                                              bool
	policy                                                             *NavigationPolicy
	permissionOrigin                                                   string
	allowed                                                            map[string]bool
	panel                                                              standalonePanel
	approved                                                           string // one allowed GET, consumed by the exact request
	retryOnConnect                                                     bool
}

type standalonePanel struct {
	Kind       string `json:"kind"`
	URL        string `json:"url,omitempty"`
	Host       string `json:"host,omitempty"`
	Message    string `json:"message,omitempty"`
	Count      int    `json:"count,omitempty"`
	CanRetry   bool   `json:"canRetry,omitempty"`
	choiceSent bool
}

func (b *standaloneBrowser) ready() bool { return b.status == "connected" || b.status == "local" }

func (b *standaloneBrowser) notify() {
	select {
	case b.wake <- struct{}{}:
	default:
	}
}

func (b *standaloneBrowser) emit(e controlEvent) {
	e.TunnelID = b.id
	e.TunnelName = b.name
	writeControl(b.out, e)
}

func (b *standaloneBrowser) releaseProfiles() {
	sessions := make([]*mullvad.Session, 0, len(b.profiles))
	for _, p := range b.profiles {
		sessions = append(sessions, p.session)
	}
	mullvad.CloseSessions(sessions, nil)
	for _, p := range b.profiles {
		p.cleanup()
	}
	clear(b.profiles)
	clear(b.tabs)
	b.tabs = nil
	b.active = nil
	b.restoreCount = 0
	b.pendingRestore, b.failedRestore = nil, nil
	b.sessionRecorded, b.restoreAccepted = false, false
	b.notice = ""
	b.dirty = false
}

func (b *standaloneBrowser) snapshot() {
	if b.restoring || b.restoreCount > 0 {
		return
	}
	var rows []browserprotocol.TabSnapshot
	for _, t := range b.tabs {
		address := t.url
		if address == "" {
			address = t.entry
		}
		if address == "" {
			address = t.requested
		}
		if !t.home && isNavigableTabURL(address) {
			rows = append(rows, browserprotocol.TabSnapshot{SiteID: t.siteID, Name: t.name, URL: address, KeepLogin: t.keep})
		}
	}
	for _, failed := range b.failedRestore {
		rows = append(rows, failed.saved.TabSnapshot)
	}
	for _, r := range b.pendingRestore {
		rows = append(rows, r.TabSnapshot)
	}
	// Starting the browser and closing its home page must preserve the session
	// already on disk. After a real tab was recorded, closing the last one clears it.
	if len(rows) == 0 && !b.sessionRecorded {
		return
	}
	b.sessionRecorded = true
	b.emit(controlEvent{Event: "tabs-snapshot", Tabs: rows})
}

func (b *standaloneBrowser) tabByID(id string) *standaloneTab {
	for _, t := range b.tabs {
		if t.id == id {
			return t
		}
	}
	return nil
}

func (b *standaloneBrowser) tabByName(name string) *standaloneTab {
	for _, t := range b.tabs {
		if !t.home && t.name == name {
			return t
		}
	}
	return nil
}

func (b *standaloneBrowser) tabFor(p *standaloneProfile, id string) *standaloneTab {
	for _, t := range b.tabs {
		if t.profile == p && t.context == id {
			return t
		}
	}
	return nil
}

func (b *standaloneBrowser) call(p *standaloneProfile, method string, params, out any) error {
	ctx, cancel := context.WithTimeout(b.ctx, 4*time.Second)
	defer cancel()
	return p.session.Call(ctx, method, params, out)
}

func (b *standaloneBrowser) readPlacement() {
	if b.active == nil || !b.visible {
		return
	}
	w, ok := currentWindowBounds(b.active.profile.session.WindowHandle())
	if !ok {
		return
	}
	v := browserprotocol.WindowPlacement{X: w.X, Y: w.Y, Width: w.Width, Height: w.Height, Maximized: w.Maximized}
	if b.placement == nil || *b.placement != v {
		b.placement = &v
		b.emit(controlEvent{Event: "state", Window: &v, Status: b.status})
	}
}

func (b *standaloneBrowser) rememberWindow() {
	if b.active == nil {
		return
	}
	b.readPlacement()
	b.snapshot()
	b.emit(controlEvent{Event: "tunnel-closed", Window: b.placement})
}

func (b *standaloneBrowser) state(t *standaloneTab) {
	if t != b.active {
		return
	}
	b.emit(controlEvent{Event: "state", TabID: t.id, TabName: t.name, URL: t.url, Status: b.status, Loading: t.loading, CanGoBack: t.canBack, CanGoForward: t.canForward})
}

func (b *standaloneBrowser) updatePolicy(c controlCommand) {
	b.policy.AllowExternal = c.AllowExternal
	b.policy.AllowHosts = slices.Clone(c.AllowHosts)
	b.policy.LocalOrigins = slices.Clone(c.LocalOrigins)
	b.policy.DisableDomainWhitelist = c.DisableDomainWhitelist
	b.policy.Home = c.Home
	for _, p := range b.profiles {
		p.homeSent = false
	}
	for _, t := range b.tabs {
		t.approved = ""
		t.allowExternal = c.AllowExternal
		t.policy.SetAllowHosts(c.AllowHosts)
		t.policy.SetLocalOrigins(c.LocalOrigins)
		t.policy.SetAllowAll(c.AllowExternal && c.DisableDomainWhitelist)
	}
	b.dirty = true
}

func (b *standaloneBrowser) command(c controlCommand) (controlEvent, error) {
	var reply controlEvent
	// Only process-level diagnostics are unscoped. An explicitly supplied
	// foreign ID is always a protocol error, even for a diagnostic command.
	if c.Identity != b.id && (c.Identity != "" || c.Cmd != "ping" && c.Cmd != "stats" && c.Cmd != "shutdown") {
		return reply, errors.New("命令的浏览器实例与本进程不匹配")
	}
	reply.TunnelID = b.id
	switch c.Cmd {
	case "ping":
		reply.Event = "pong"
	case "stats":
		reply.Event = "stats"
		reply.Blocked = b.engine.BlockedCount()
		reply.LastTarget, reply.LastReason = b.engine.LastBlocked()
	case "shutdown":
		if b.active != nil {
			b.rememberWindow()
		}
		reply.Event = "closed"
	case "tunnel-open", "tunnel-open-tab":
		b.updatePolicy(c)
		b.name = c.TunnelName
		b.updateStatus(c.Status)
		b.theme = c.Theme
		if len(b.tabs) == 0 {
			b.zone = c.TimeZone
			b.placement = c.Window
			if _, err := b.newTab("起始页", "", PageOptions{KeepLogin: true}, true); err != nil {
				return reply, err
			}
			if err := b.selectTab(b.tabs[0]); err != nil {
				b.releaseProfiles()
				return reply, err
			}
		}
		if c.Cmd == "tunnel-open" {
			if err := b.publish(); err != nil {
				return reply, err
			}
			reply.Event = "tunnel-opened"
		} else {
			if !b.ready() || b.restoreCount > 0 {
				return reply, errors.New("浏览器正在等待链路或会话恢复选择")
			}
			opts := PageOptions{SiteID: c.SiteID, PermissionOrigin: c.PermissionOrigin, KeepLogin: c.KeepLogin, Permissions: c.Permissions, AllowWebRTC: c.AllowWebRTC}
			if err := b.openTab(c.Site, c.URL, opts, true); err != nil {
				return reply, err
			}
			reply.Event = "tab-opened"
			reply.TabName = c.Site
			reply.URL = c.URL
		}
		// Tab selection within one profile does not reactivate its native
		// window. Only an explicit manager launch should restore it here.
		if b.visible {
			if err := b.active.profile.session.PresentWindow(); err != nil {
				return reply, err
			}
		}
	case "tunnel-status":
		b.updateStatus(c.Status)
		reply.Event = "status-updated"
	case "tunnel-theme":
		b.theme = c.Theme
		b.dirty = true
		reply.Event = "theme-updated"
	case "tunnel-policy":
		c.AllowExternal = b.policy.AllowExternal
		b.updatePolicy(c)
		reply.Event = "tunnel-policy-updated"
	case "tab-policy":
		for _, t := range b.tabs {
			if t.name == c.Site {
				t.approved = ""
				t.policy.SetAllowHosts(c.AllowHosts)
			}
		}
		reply.Event = "tab-policy-updated"
	case "tab-permissions":
		if c.SiteID == "" {
			return reply, errors.New("缺少站点 ID")
		}
		b.updateRestorePermissions(c)
		var applyErr error
		for _, t := range b.tabs {
			if t.siteID == c.SiteID {
				active, err := b.setPermissions(t, c.PermissionOrigin, c.Permissions, c.AllowWebRTC)
				reply.ActivePeers = reply.ActivePeers || active
				applyErr = errors.Join(applyErr, err)
			}
		}
		if applyErr != nil {
			return reply, applyErr
		}
		reply.Event = "tab-permissions-updated"
	case "tunnel-close":
		if b.active != nil {
			b.rememberWindow()
			b.releaseProfiles()
		}
		reply.Event = "tunnel-closed"
	case "session-restore":
		if err := b.restore(c.RestoreTabs); err != nil {
			return reply, err
		}
		reply.Event = "session-restored"
	case "session-prompt":
		if b.active == nil || c.Count <= 0 {
			return reply, errors.New("浏览器尚未打开或会话数量无效")
		}
		b.restoreCount = c.Count
		b.dirty = true
		reply.Event = "session-prompt-shown"
	case "session-prompt-done":
		b.restoreCount = 0
		b.dirty = true
		reply.Event = "session-prompt-done"
	case "domain-decision":
		var target *standaloneTab
		for _, t := range b.tabs {
			if c.TabID != "" && t.id != c.TabID {
				continue
			}
			if t.name == c.Site && t.panel.Kind == "domain" && t.panel.URL == c.URL {
				if target != nil {
					return reply, errors.New("有多个待确认标签")
				}
				target = t
			}
		}
		if target == nil {
			return reply, errors.New("此授权请求已失效")
		}
		if err := b.domainDecision(target, c.Decision); err != nil {
			return reply, err
		}
		reply.Event = "domain-decided"
	case "tab-close", "tab-activate":
		t := b.tabByName(c.Site)
		if t != nil {
			if c.Cmd == "tab-close" {
				if err := b.closeTab(t, false); err != nil {
					return reply, err
				}
			} else if err := b.selectTab(t); err != nil {
				return reply, err
			}
		}
		reply.Event = map[string]string{"tab-close": "tab-closed", "tab-activate": "tab-activated"}[c.Cmd]
	case "nav-back", "nav-forward", "nav-reload", "nav-stop":
		if b.active != nil {
			if err := b.navigation(b.active, strings.TrimPrefix(c.Cmd, "nav-")); err != nil {
				return reply, err
			}
		}
		reply.Event = "navigated"
	case "credential-result":
		b.notice = c.Message
		b.dirty = true
		reply.Event = "credential-result-shown"
	case "check-password-import", "import-password":
		p := b.profiles["persistent"]
		ready := p != nil && slices.ContainsFunc(b.tabs, func(t *standaloneTab) bool {
			return t.profile == p && t.keep && !t.home && isNavigableTabURL(t.url)
		})
		if c.Cmd == "check-password-import" {
			reply.Event = "password-import-ready"
			reply.OK = ready
			return reply, nil
		}
		if !ready {
			return reply, errors.New("请先打开一个保留登录的站点")
		}
		var imported bool
		if err := b.call(p, "login.import", map[string]string{"origin": c.URL, "username": c.Username, "password": c.Password}, &imported); err != nil {
			return reply, errors.New("无法将密码写入此浏览器")
		}
		reply.Event = "password-imported"
		reply.OK = imported
		return reply, nil
	default:
		return reply, fmt.Errorf("未知的独立浏览器命令：%s", c.Cmd)
	}
	reply.OK = true
	return reply, nil
}
