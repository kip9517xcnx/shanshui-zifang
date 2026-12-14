//go:build windows

package browserhost

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

type controlCommand = browserprotocol.Command

type controlEvent = browserprotocol.Event

type controlSite struct {
	page *Page
}

type ControlOptions struct {
	Visible bool
}

type ControlOption func(*ControlOptions)

func WithVisible(visible bool) ControlOption {
	return func(options *ControlOptions) { options.Visible = visible }
}

// RunControl runs a long-lived browserhost over a line-delimited JSON channel.
// This is the M0-C development channel; production will move this contract to
// a named pipe and version it.
func RunControl(ctx context.Context, userDataDir string, in io.Reader, out io.Writer, options ...ControlOption) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))

	opts := ControlOptions{}
	for _, option := range options {
		option(&opts)
	}

	if taskbarID := os.Getenv("SHANSHUI_BROWSERHOST_TASKBAR_ID"); taskbarID != "" {
		setTaskbarIdentity(taskbarID)
	}
	host, err := startHost(ctx, userDataDir, browserHostArgs(), opts.Visible)
	if err != nil {
		writeControl(out, controlEvent{Event: "error", Error: err.Error()})
		return err
	}
	defer host.Close()
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if err := host.enableMullvad(executable, userDataDir); err != nil {
		writeControl(out, controlEvent{Event: "error", Error: err.Error()})
		return err
	}
	host.onSiteClosed = func(site string) {
		writeControl(out, controlEvent{Event: "site-closed", Site: site})
	}
	host.onAddSite = func(browserID, address, title string) {
		// The keyboard gesture is in this process; the parent owns the site form.
		user32.NewProc("AllowSetForegroundWindow").Call(uintptr(os.Getppid()))
		writeControl(out, controlEvent{Event: "add-site-request", TunnelID: browserID, URL: address, Title: title})
	}
	host.onTunnelState = func(state TunnelState) {
		event := "state"
		if state.Tabs != nil {
			event = "tabs-snapshot"
		} else if state.Closed {
			event = "tunnel-closed"
		} else if state.TabClosed {
			event = "tab-closed"
		}
		writeControl(out, controlEvent{
			Event: event, TunnelID: state.TunnelID, TunnelName: state.TunnelName,
			TabID: state.TabID, TabName: state.TabName, URL: state.URL, Status: state.Status,
			Loading: state.Loading, CanGoBack: state.CanGoBack, CanGoForward: state.CanGoForward,
			Blocked: state.Blocked, Tabs: state.Tabs, Window: state.Window, ClosedRestoreTab: state.ClosedRestoreTab,
		})
	}
	host.onDomainPrompt = func(prompt DomainPrompt) {
		writeControl(out, controlEvent{
			Event: "domain-prompt", TunnelID: prompt.TunnelID, TabName: prompt.SiteName,
			Host: prompt.Host, URL: prompt.URL,
		})
	}
	host.onDomainChoice = func(choice DomainChoice) {
		writeControl(out, controlEvent{
			Event: "domain-choice", TunnelID: choice.TunnelID, TabName: choice.SiteName,
			Host: choice.Host, URL: choice.URL, Decision: choice.Decision,
		})
	}
	host.onSessionChoice = func(choice SessionChoice) {
		writeControl(out, controlEvent{
			Event: "session-choice", TunnelID: choice.TunnelID, Restore: choice.Restore, Remember: choice.Remember,
		})
	}
	host.onCredentialSave = func(credential CredentialSave) {
		writeControl(out, controlEvent{
			Event: "credential-save", TunnelID: credential.TunnelID, TabName: credential.Site,
			Host: credential.Host, URL: credential.URL,
			Username: credential.Username, Password: credential.Password,
		})
	}

	sites := make(map[string]*controlSite)
	writeControl(out, controlEvent{Event: "ready"})

	cmdCh := make(chan controlCommand)
	errCh := make(chan error, 1)
	go readControlCommands(in, cmdCh, errCh)

	for {
		host.processMullvadEvents()
		host.processPendingAddresses()
		host.processPendingRetries()
		select {
		case <-ctx.Done():
			writeControl(out, controlEvent{Event: "closed"})
			return ctx.Err()
		case err := <-errCh:
			if err != nil {
				writeControl(out, controlEvent{Event: "error", Error: err.Error()})
			}
			writeControl(out, controlEvent{Event: "closed"})
			return err
		case cmd, ok := <-cmdCh:
			if !ok {
				writeControl(out, controlEvent{Event: "closed"})
				return nil
			}
			reply := controlEvent{ID: cmd.ID}
			switch cmd.Cmd {
			case "import-password":
				session := host.mullvadSessions["persistent"]
				if window := host.tunnelWindows[cmd.Identity]; window == nil || window.closed || session == nil || !session.Interactive() {
					reply.Error = "请先在所选浏览器中打开一个保留登录状态的站点，再导入密码"
					break
				}
				callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
				err := session.Call(callCtx, "login.import", map[string]string{"origin": cmd.URL, "username": cmd.Username, "password": cmd.Password}, &reply.OK)
				cancel()
				if err != nil {
					reply.Error = "浏览器无法写入该条密码，请检查其登录保存状态后重试"
					break
				}
				reply.Event = "password-imported"
			case "tunnel-open":
				if cmd.Identity == "" {
					reply.Error = "tunnel-open requires identity"
					break
				}
				window, err := host.OpenTunnelWithOptions(cmd.Identity, cmd.TunnelName, cmd.Status, PageOptions{
					AllowHosts: cmd.AllowHosts, KeepLogin: true, Permissions: cmd.Permissions,
					AllowWebRTC: cmd.AllowWebRTC, AllowExternal: cmd.AllowExternal,
					LocalOrigins: cmd.LocalOrigins, Home: cmd.Home, Theme: cmd.Theme, TimeZone: cmd.TimeZone, Window: cmd.Window, DisableDomainWhitelist: cmd.DisableDomainWhitelist,
				})
				if err != nil {
					reply.Error = err.Error()
					break
				}
				window.prepareMullvadStartup(cmd.Site, cmd.KeepLogin)
				reply.Event = "tunnel-opened"
				reply.TunnelID = cmd.Identity
				reply.OK = true
			case "tunnel-open-tab":
				if cmd.Identity == "" || cmd.Site == "" || cmd.URL == "" {
					reply.Error = "tunnel-open-tab requires identity, site and url"
					break
				}
				if _, err := host.OpenTunnelTab(cmd.Identity, cmd.TunnelName, cmd.Site, cmd.URL, cmd.Status, PageOptions{
					SiteID: cmd.SiteID, PermissionOrigin: cmd.PermissionOrigin,
					AllowHosts: cmd.AllowHosts, KeepLogin: cmd.KeepLogin,
					Permissions: cmd.Permissions, AllowWebRTC: cmd.AllowWebRTC, AllowExternal: cmd.AllowExternal,
					LocalOrigins: cmd.LocalOrigins, Home: cmd.Home, Theme: cmd.Theme, TimeZone: cmd.TimeZone, Window: cmd.Window, DisableDomainWhitelist: cmd.DisableDomainWhitelist,
				}); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "tab-opened"
				reply.TunnelID = cmd.Identity
				reply.TabName = cmd.Site
				reply.URL = cmd.URL
				reply.OK = true
			case "tab-policy":
				if cmd.Identity == "" || cmd.Site == "" {
					reply.Error = "tab-policy requires identity and site"
					break
				}
				host.UpdateTabPolicy(cmd.Identity, cmd.Site, cmd.AllowHosts)
				reply.Event = "tab-policy-updated"
				reply.OK = true
			case "tunnel-policy":
				if cmd.Identity == "" {
					reply.Error = "tunnel-policy requires identity"
					break
				}
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.UpdateTunnelPolicy(cmd.AllowHosts, cmd.LocalOrigins, cmd.Home, cmd.DisableDomainWhitelist)
				}
				reply.Event = "tunnel-policy-updated"
				reply.OK = true
			case "session-restore":
				window := host.tunnelWindows[cmd.Identity]
				if window == nil {
					reply.Error = "browser window is closed"
					break
				}
				if err := window.restoreSessionTabs(cmd.RestoreTabs); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "session-restored"
				reply.OK = true
			case "session-prompt":
				if cmd.Identity == "" {
					reply.Error = "session-prompt requires identity"
					break
				}
				if host.tunnelWindows[cmd.Identity] == nil {
					reply.Error = "tunnel window is not open"
					break
				}
				host.ShowSessionPrompt(cmd.Identity, cmd.Count)
				reply.Event = "session-prompt-shown"
				reply.OK = true
			case "session-prompt-done":
				if cmd.Identity == "" {
					reply.Error = "session-prompt-done requires identity"
					break
				}
				host.FinishSessionPrompt(cmd.Identity)
				reply.Event = "session-prompt-done"
				reply.OK = true
			case "credential-result":
				if cmd.Identity == "" {
					reply.Error = "credential-result requires identity"
					break
				}
				host.ShowCredentialResult(cmd.Identity, cmd.OK, cmd.Message)
				reply.Event = "credential-result-shown"
				reply.OK = true
			case "tab-permissions":
				if cmd.Identity == "" || cmd.SiteID == "" {
					reply.Error = "tab-permissions requires identity and site ID"
					break
				}
				if err := host.UpdateTabPermissions(cmd.Identity, cmd.SiteID, cmd.PermissionOrigin, cmd.Permissions); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "tab-permissions-updated"
				reply.OK = true
			case "domain-decision":
				if cmd.Identity == "" || cmd.Site == "" || cmd.URL == "" {
					reply.Error = "domain-decision requires identity, site and url"
					break
				}
				allow := cmd.Decision == "allow-once" || cmd.Decision == "allow-always"
				permanent := cmd.Decision == "allow-always"
				if err := host.ResolveDomainPrompt(cmd.Identity, cmd.Site, cmd.URL, allow, permanent); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "domain-decided"
				reply.OK = true
			case "tunnel-status":
				host.UpdateTunnelStatus(cmd.Identity, cmd.Status)
				reply.Event = "status-updated"
				reply.OK = true
			case "tunnel-theme":
				host.UpdateTunnelTheme(cmd.Identity, cmd.Theme)
				reply.Event = "theme-updated"
				reply.OK = true
			case "tab-close":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.CloseTabByName(cmd.Site)
				}
				reply.Event = "tab-closed"
				reply.OK = true
			case "tab-activate":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.ActivateTabByName(cmd.Site)
				}
				reply.Event = "tab-activated"
				reply.OK = true
			case "nav-back":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.NavBack()
				}
				reply.Event = "navigated"
				reply.OK = true
			case "nav-forward":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.NavForward()
				}
				reply.Event = "navigated"
				reply.OK = true
			case "nav-reload":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.NavReload()
				}
				reply.Event = "navigated"
				reply.OK = true
			case "nav-stop":
				if w := host.tunnelWindows[cmd.Identity]; w != nil {
					w.NavStop()
				}
				reply.Event = "navigated"
				reply.OK = true
			case "tunnel-close":
				host.CloseTunnel(cmd.Identity)
				reply.Event = "tunnel-closed"
				reply.OK = true
			case "open":
				if cmd.Site == "" || cmd.URL == "" {
					reply.Error = "open requires site and url"
					break
				}
				siteKey := browserprotocol.PageKey(cmd.Site, cmd.Identity)
				site := sites[siteKey]
				if site != nil && site.page.Closed() {
					delete(sites, siteKey)
					site = nil
				}
				if site == nil {
					keepLogin := cmd.KeepLogin
					if cmd.Identity == "" {
						keepLogin = true
					}
					page, err := host.OpenWithOptions(PageOptions{
						SiteName: cmd.Site, Identity: cmd.Identity, URL: cmd.URL, AllowHosts: cmd.AllowHosts,
						KeepLogin: keepLogin, Permissions: cmd.Permissions, AllowWebRTC: cmd.AllowWebRTC,
						AllowExternal:          cmd.AllowExternal && cmd.Identity != "",
						DisableDomainWhitelist: cmd.DisableDomainWhitelist,
					})
					if err != nil {
						reply.Error = err.Error()
						break
					}
					sites[siteKey] = &controlSite{page: page}
				} else {
					site.page.SetAllowHosts(cmd.AllowHosts)
					if err := site.page.SetPermissions(cmd.Permissions); err != nil {
						reply.Error = err.Error()
						break
					}
					if err := site.page.Navigate(cmd.URL); err != nil {
						reply.Error = err.Error()
						break
					}
				}
				reply.Event = "opened"
				reply.OK = true
			case "block":
				if cmd.Site == "" || cmd.HTML == "" {
					reply.Error = "block requires site and html"
					break
				}
				site := sites[browserprotocol.PageKey(cmd.Site, cmd.Identity)]
				if site == nil {
					reply.Error = "unknown site " + cmd.Site
					break
				}
				if err := site.page.NavigateToString(cmd.HTML); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "blocked"
				reply.OK = true
			case "unblock", "navigate":
				if cmd.Site == "" || cmd.URL == "" {
					reply.Error = cmd.Cmd + " requires site and url"
					break
				}
				site := sites[browserprotocol.PageKey(cmd.Site, cmd.Identity)]
				if site == nil {
					reply.Error = "unknown site " + cmd.Site
					break
				}
				if err := site.page.Navigate(cmd.URL); err != nil {
					reply.Error = err.Error()
					break
				}
				reply.Event = "unblocked"
				reply.OK = true
			case "ping":
				reply.Event = "pong"
				reply.OK = true
			case "stats":
				lastTarget, lastReason := host.LastBlocked()
				reply.Event = "stats"
				reply.OK = true
				reply.Blocked = host.BlockedCount()
				reply.LastTarget = lastTarget
				reply.LastReason = lastReason
				reply.TrackingLevel = host.TrackingLevel()
			case "shutdown":
				reply.Event = "closed"
				reply.OK = true
				writeControl(out, reply)
				return nil
			default:
				reply.Error = "unknown command " + cmd.Cmd
			}
			writeControl(out, reply)
		default:
			if !pumpOnce() {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
}

func readControlCommands(in io.Reader, out chan<- controlCommand, errOut chan<- error) {
	defer close(out)
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var cmd controlCommand
		if err := json.Unmarshal(line, &cmd); err != nil {
			errOut <- fmt.Errorf("invalid control command: %w", err)
			return
		}
		out <- cmd
	}
	if err := scanner.Err(); err != nil {
		errOut <- err
	}
}

var controlWriteMu sync.Mutex

func writeControl(out io.Writer, event controlEvent) {
	controlWriteMu.Lock()
	defer controlWriteMu.Unlock()
	data, err := json.Marshal(event)
	if err != nil {
		return
	}
	data = append(data, '\n')
	_, _ = out.Write(data)
}

// ControlUserDataDir returns the configured browserhost data root.
func ControlUserDataDir(base string) string {
	if v := os.Getenv("SHANSHUI_TEST_DIR"); v != "" {
		return v
	}
	return base
}
