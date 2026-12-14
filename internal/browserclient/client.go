package browserclient

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

type event = browserprotocol.Event

// DomainPrompt is emitted when a page tries to open a top-level host outside
// its allowlist. The management UI decides whether to allow it once, add it to
// the site whitelist permanently, or deny it.
type DomainPrompt struct {
	TunnelID string
	TabID    string
	TabName  string
	Host     string
	URL      string
}

// DomainChoice is the user's click on the in-browser authorization card.
type DomainChoice struct {
	TunnelID string
	TabID    string
	TabName  string
	Host     string
	URL      string
	Decision string
}

// SessionChoice is the user's click on the in-browser session recovery card.
type SessionChoice struct {
	TunnelID string
	Restore  bool
	Remember bool
}

// AddSiteRequest asks the management window to open a draft for the current page.
type AddSiteRequest struct {
	BrowserID string `json:"browserId"`
	URL       string `json:"url"`
	Title     string `json:"title"`
}

// CredentialSave is sent only after the user clicks Save on the in-browser
// password prompt.
type CredentialSave struct {
	TunnelID string
	Site     string
	Host     string
	URL      string
	Username string
	Password string
}

type TunnelState struct {
	SiteID        *string
	SiteStillOpen bool
	TunnelID      string
	TunnelName    string
	TabID         string
	TabName       string
	URL           string
	Status        string
	Loading       bool
	CanGoBack     bool
	CanGoForward  bool
	Blocked       int64
	Closed        bool
	TabClosed     bool
	Tabs          []browserprotocol.TabSnapshot
	Window        *browserprotocol.WindowPlacement

	ClosedRestoreTab *browserprotocol.TabSnapshot
}

type Stats struct {
	Blocked       int64
	LastTarget    string
	LastReason    string
	TrackingLevel int32
}

type command = browserprotocol.Command

// TabOptions carries per-site browser policy for a tunnel tab.
type TabOptions struct {
	SiteID, PermissionOrigin string
	TimeZone                 string
	AllowHosts               []string
	KeepLogin                bool
	Permissions              []string
	AllowWebRTC              bool
	AllowExternal            bool
	// DisableDomainWhitelist turns off the domain whitelist for this tab's external
	// traffic. The browser host ignores it unless AllowExternal is also set.
	DisableDomainWhitelist bool
	// LocalOrigins are the tunnel's local forward origins, e.g.
	// http://127.0.0.1:19080. They are allowed in every tab of the tunnel.
	LocalOrigins []string
	// StartupSite identifies the first requested site to prepare while connecting.
	StartupSite string
	// Home is the tunnel start page content.
	Home browserprotocol.HomeData
	// Theme is system | light | dark.
	Theme string
	// Window restores the tunnel browser's last normal rectangle.
	Window *browserprotocol.WindowPlacement
}

// Options configures a browserhost child process.
type Options struct {
	// InstanceID binds a production browser process and its event stream to one browser.
	InstanceID string
	UserData   string
	Visible    bool
	// RuntimeDir identifies the verified Gecko installation independently of
	// the controller executable stored under runtime/browser.
	RuntimeDir string
	// ProxyAddr is the per-tunnel loopback HTTP proxy. Tunnel browsers always
	// receive it so external traffic cannot bypass the tunnel.
	ProxyAddr string
	// FailClosed points the browser at a dead proxy when no per-tunnel proxy
	// could be created, preventing a direct fallback.
	FailClosed bool
	// TaskbarID gives this browserhost process its own Windows taskbar
	// identity. Each tunnel must use a different value.
	TaskbarID string
	// OnLog receives browserhost stderr lines for the management log.
	OnLog func(string)
}

// Host controls one child through its private inherited stdin/stdout pipes.
type Host struct {
	instanceID      string
	cmd             *exec.Cmd
	stdin           io.WriteCloser
	disconnected    atomic.Bool
	mu              sync.Mutex
	next            atomic.Int64
	events          chan event
	states          chan TunnelState
	closed          chan string
	prompts         chan DomainPrompt
	choices         chan DomainChoice
	sessionChoices  chan SessionChoice
	addSiteRequests chan AddSiteRequest
	credentialSaves chan CredentialSave
	exited          chan struct{}
	errMu           sync.Mutex
	exitErr         error
	once            sync.Once
}

func Start(executable, userData string, visible bool) (*Host, error) {
	return StartWithOptions(executable, Options{UserData: userData, Visible: visible})
}

func StartWithOptions(executable string, opts Options) (*Host, error) {
	args := []string{"--browserhost-control"} // legacy diagnostic entry point
	if opts.InstanceID != "" {
		args = []string{"--instance", opts.InstanceID}
	}
	cmd := exec.Command(executable, args...)
	failClosed := "0"
	if opts.FailClosed {
		failClosed = "1"
	}
	env := append(cmd.Environ(),
		"SHANSHUI_BROWSERHOST_DATA="+opts.UserData,
		fmt.Sprintf("SHANSHUI_BROWSERHOST_VISIBLE=%t", opts.Visible),
		"SHANSHUI_BROWSERHOST_PROXY="+opts.ProxyAddr,
		"SHANSHUI_BROWSERHOST_FAIL_CLOSED="+failClosed,
		"SHANSHUI_BROWSERHOST_TASKBAR_ID="+opts.TaskbarID,
	)
	if opts.RuntimeDir != "" {
		env = append(env, "SHANSHUI_MULLVAD_DIR="+opts.RuntimeDir)
	}
	cmd.Env = env
	return startController(cmd, opts)
}

func startController(cmd *exec.Cmd, opts Options) (*Host, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	// Own the read ends. Cmd.Wait closes StdoutPipe and StderrPipe as soon
	// as the child exits, even while a final reply is still being decoded.
	stdout, replies, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	stderr, logs, err := os.Pipe()
	if err != nil {
		stdout.Close()
		replies.Close()
		return nil, err
	}
	cmd.Stdout, cmd.Stderr = replies, logs
	stdin, err := cmd.StdinPipe()
	if err == nil {
		err = cmd.Start()
	}
	replies.Close()
	logs.Close()
	if err != nil {
		stdout.Close()
		stderr.Close()
		return nil, err
	}

	h := &Host{
		instanceID:      opts.InstanceID,
		cmd:             cmd,
		stdin:           stdin,
		events:          make(chan event, 128),
		states:          make(chan TunnelState, 128),
		closed:          make(chan string, 16),
		prompts:         make(chan DomainPrompt, 16),
		choices:         make(chan DomainChoice, 16),
		sessionChoices:  make(chan SessionChoice, 16),
		addSiteRequests: make(chan AddSiteRequest, 16),
		credentialSaves: make(chan CredentialSave, 16),
		exited:          make(chan struct{}),
	}
	var readers sync.WaitGroup
	readers.Go(func() {
		h.readLoop(stdout)
		stdout.Close()
		// A controller with no reply stream cannot serve a subsequent open.
		// Allow it to finish cleanup after stdin closes, then reap a stuck one.
		select {
		case <-h.exited:
		case <-time.After(2 * time.Second):
			h.kill()
		}
	})
	readers.Go(func() {
		defer stderr.Close()
		readStderr(stderr, opts.OnLog)
	})
	go func() {
		err := cmd.Wait()
		h.errMu.Lock()
		h.exitErr = err
		h.errMu.Unlock()
		close(h.exited)
		// A surviving descendant may still hold an inherited output handle.
		release := time.AfterFunc(2*time.Second, func() {
			stdout.Close()
			stderr.Close()
		})
		readers.Wait()
		release.Stop()
	}()
	if err := h.waitReady(20 * time.Second); err != nil {
		h.kill()
		// No state consumer is installed when startup fails.
		for range h.states {
		}
		return nil, err
	}
	return h, nil
}

func (h *Host) readLoop(reader io.Reader) {
	// EOF ends all possible replies, even if the controller is still exiting.
	defer close(h.events)
	stateInput := make(chan TunnelState)
	go h.forwardTunnelStates(stateInput)
	defer close(stateInput)
	defer close(h.sessionChoices)
	defer close(h.addSiteRequests)
	if h.closed != nil {
		defer close(h.closed)
	}
	if h.prompts != nil {
		defer close(h.prompts)
	}
	if h.choices != nil {
		defer close(h.choices)
	}
	if h.credentialSaves != nil {
		defer close(h.credentialSaves)
	}
	defer h.closeInput()
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		var ev event
		if err := json.Unmarshal(scanner.Bytes(), &ev); err != nil {
			continue
		}
		if h.instanceID != "" {
			if ev.TunnelID != "" && ev.TunnelID != h.instanceID {
				continue
			}
			// Unsolicited events carry the browser identity. A legacy site name
			// alone must never be resolved against the other open browsers.
			if ev.ID == 0 && ev.Event != "ready" && ev.Event != "error" && ev.Event != "closed" && ev.TunnelID != h.instanceID {
				continue
			}
		}
		if ev.Event == "site-closed" && ev.Site != "" {
			select {
			case h.closed <- ev.Site:
			default:
			}
			continue
		}
		if ev.Event == "domain-prompt" && ev.Host != "" {
			select {
			case h.prompts <- DomainPrompt{TunnelID: ev.TunnelID, TabID: ev.TabID, TabName: ev.TabName, Host: ev.Host, URL: ev.URL}:
			default:
			}
			continue
		}
		if ev.Event == "domain-choice" && ev.Decision != "" {
			select {
			case h.choices <- DomainChoice{
				TunnelID: ev.TunnelID, TabID: ev.TabID, TabName: ev.TabName, Host: ev.Host, URL: ev.URL, Decision: ev.Decision,
			}:
			default:
			}
			continue
		}
		if ev.Event == "session-choice" {
			select {
			case h.sessionChoices <- SessionChoice{TunnelID: ev.TunnelID, Restore: ev.Restore, Remember: ev.Remember}:
			default:
			}
			continue
		}
		if ev.Event == "add-site-request" {
			select {
			case h.addSiteRequests <- AddSiteRequest{BrowserID: ev.TunnelID, URL: ev.URL, Title: ev.Title}:
			default:
			}
			continue
		}
		if ev.Event == "credential-save" && ev.Password != "" {
			select {
			case h.credentialSaves <- CredentialSave{
				TunnelID: ev.TunnelID, Site: ev.TabName, Host: ev.Host, URL: ev.URL,
				Username: ev.Username, Password: ev.Password,
			}:
			default:
			}
			continue
		}
		if ev.Event == "tabs-snapshot" {
			tabs := ev.Tabs
			if tabs == nil {
				tabs = []browserprotocol.TabSnapshot{}
			}
			stateInput <- TunnelState{TunnelID: ev.TunnelID, TunnelName: ev.TunnelName, Tabs: tabs}
			continue
		}
		if ev.ID == 0 {
			switch ev.Event {
			case "state", "tunnel-closed", "tab-closed":
				stateInput <- TunnelState{
					TunnelID: ev.TunnelID, TunnelName: ev.TunnelName, TabID: ev.TabID, SiteID: ev.SiteID,
					TabName: ev.TabName, URL: ev.URL, Status: ev.Status, Loading: ev.Loading,
					CanGoBack: ev.CanGoBack, CanGoForward: ev.CanGoForward, Blocked: ev.Blocked,
					Closed: ev.Event == "tunnel-closed", TabClosed: ev.Event == "tab-closed", Window: ev.Window,
					ClosedRestoreTab: ev.ClosedRestoreTab, SiteStillOpen: ev.SiteStillOpen,
				}
				continue
			}
		}
		// There is only one outstanding command. An unbounded stream of
		// unexpected replies must not strand the reader during shutdown.
		select {
		case h.events <- ev:
		default:
			return
		}
	}
}

// Keep snapshots and close events in order without blocking command replies
// while the management process is writing the session file.
func (h *Host) forwardTunnelStates(input <-chan TunnelState) {
	defer close(h.states)
	var pending []TunnelState
	for input != nil || len(pending) > 0 {
		var output chan<- TunnelState
		var next TunnelState
		if len(pending) > 0 {
			output, next = h.states, pending[0]
		}
		select {
		case state, ok := <-input:
			if ok {
				pending = append(pending, state)
			} else {
				input = nil
			}
		case output <- next:
			pending[0] = TunnelState{}
			pending = pending[1:]
		}
	}
}

func readStderr(reader io.Reader, onLog func(string)) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		if onLog != nil {
			onLog(scanner.Text())
		}
	}
}

func (h *Host) waitReady(timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case ev, ok := <-h.events:
			if !ok {
				return fmt.Errorf("browserhost exited before ready")
			}
			if ev.Event == "ready" {
				return nil
			}
			if ev.Event == "error" {
				return fmt.Errorf("browserhost: %s", ev.Error)
			}
		case <-deadline.C:
			return fmt.Errorf("timeout waiting for browserhost ready")
		}
	}
}

// Alive reports whether the controller is still usable for new commands.
func (h *Host) Alive() bool {
	if h.disconnected.Load() {
		return false
	}
	select {
	case <-h.exited:
		return false
	default:
		return true
	}
}

// WaitExit closes when the child process has exited.
func (h *Host) WaitExit() <-chan struct{} {
	return h.exited
}

// ClosedSites reports browserhost windows closed by the user/webview.
func (h *Host) ClosedSites() <-chan string {
	return h.closed
}

func (h *Host) ExitError() error {
	h.errMu.Lock()
	defer h.errMu.Unlock()
	return h.exitErr
}

func (h *Host) PID() int {
	if h.cmd != nil && h.cmd.Process != nil {
		return h.cmd.Process.Pid
	}
	return 0
}

func (h *Host) Open(site, url string) error {
	return h.OpenIdentity(site, "", url)
}

// OpenIdentity opens a site using the WebView2 profile bound to identity
// (normally a tunnel ID). An empty identity keeps per-site profiles.
func (h *Host) OpenIdentity(site, identity, url string) error {
	_, err := h.commandFull("open", site, identity, url, "", "", "", "opened")
	return err
}

func (h *Host) Unblock(site, url string) error {
	return h.request("unblock", site, url, "", "unblocked")
}

func (h *Host) Block(site, html string) error {
	return h.request("block", site, "", html, "blocked")
}

func (h *Host) Stats() (Stats, error) {
	ev, err := h.command("stats", "", "", "", "stats")
	if err != nil {
		return Stats{}, err
	}
	return Stats{Blocked: ev.Blocked, LastTarget: ev.LastTarget, LastReason: ev.LastReason, TrackingLevel: ev.TrackingLevel}, nil
}

func (h *Host) request(name, site, url, html, want string) error {
	_, err := h.command(name, site, url, html, want)
	return err
}

func (h *Host) command(name, site, url, html, want string) (event, error) {
	return h.commandFull(name, site, "", url, html, "", "", want)
}

func (h *Host) commandWithCredentials(name, site, username, password, want string) (event, error) {
	return h.commandFull(name, site, "", "", "", username, password, want)
}

func (h *Host) commandFull(name, site, identity, url, html, username, password, want string) (event, error) {
	return h.commandStruct(command{ID: 0, Cmd: name, Site: site, Identity: identity, URL: url, HTML: html, Username: username, Password: password}, want)
}

func (h *Host) commandStruct(c command, want string) (event, error) {
	return h.commandWithTimeout(c, want, 60*time.Second)
}

func (h *Host) commandWithTimeout(c command, want string, limit time.Duration) (event, error) {
	if h.instanceID != "" && c.Identity != "" && c.Identity != h.instanceID {
		return event{}, fmt.Errorf("浏览器命令与当前实例不匹配")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cmd == nil || h.cmd.Process == nil {
		return event{}, fmt.Errorf("browserhost is closed")
	}
	if !h.Alive() {
		return event{}, fmt.Errorf("browserhost exited")
	}
	id := h.next.Add(1)
	c.ID = id
	payload, err := json.Marshal(c)
	if err != nil {
		return event{}, err
	}
	payload = append(payload, '\n')
	// A full OS pipe can block before the reply wait starts. Cover both
	// phases with the same deadline and join the writer before unlocking.
	timeout := time.NewTimer(limit)
	defer timeout.Stop()
	written := make(chan error, 1)
	go func() {
		_, err := h.stdin.Write(payload)
		written <- err
	}()
	select {
	case err := <-written:
		if err != nil {
			if !h.Alive() {
				return event{}, fmt.Errorf("browserhost exited")
			}
			h.kill()
			return event{}, fmt.Errorf("write browserhost command: %w", err)
		}
	case <-timeout.C:
		h.kill()
		<-written
		return event{}, fmt.Errorf("browserhost command %s timed out", c.Cmd)
	}
	for {
		select {
		case ev, ok := <-h.events:
			if !ok {
				return event{}, fmt.Errorf("browserhost exited")
			}
			if ev.ID != id {
				continue
			}
			if ev.Error != "" {
				return event{}, fmt.Errorf("browserhost: %s", ev.Error)
			}
			if ev.Event == want {
				if c.Cmd == "shutdown" {
					// Retire the pipe before a queued command can acquire the lock.
					h.closeInput()
				}
				return ev, nil
			}
		case <-timeout.C:
			h.kill()
			return event{}, fmt.Errorf("browserhost command %s timed out", c.Cmd)
		}
	}
}

func (h *Host) OpenTunnel(tunnelID, tunnelName, status string) error {
	return h.OpenTunnelWithOptions(tunnelID, tunnelName, status, TabOptions{})
}

// PasswordImportReady checks live tabs without sending any login data.
func (h *Host) PasswordImportReady(browserID string) (bool, error) {
	reply, err := h.commandStruct(command{Cmd: "check-password-import", Identity: browserID}, "password-import-ready")
	return reply.OK, err
}

// ImportPassword asks the open persistent browser to add one confirmed CSV row.
// Existing logins are skipped by the engine and never returned to the caller.
func (h *Host) ImportPassword(browserID, origin, username, password string) (bool, error) {
	reply, err := h.commandStruct(command{Cmd: "import-password", Identity: browserID, URL: origin, Username: username, Password: password}, "password-imported")
	return reply.OK, err
}

// OpenTunnelWithOptions opens or updates a tunnel browser with start page
// content and local forward origins.
func (h *Host) OpenTunnelWithOptions(tunnelID, tunnelName, status string, opts TabOptions) error {
	_, err := h.commandStruct(command{
		Cmd: "tunnel-open", Identity: tunnelID, TunnelName: tunnelName, Status: status, Site: opts.StartupSite,
		AllowHosts: opts.AllowHosts, KeepLogin: opts.KeepLogin, Permissions: opts.Permissions,
		AllowWebRTC: opts.AllowWebRTC, AllowExternal: opts.AllowExternal,
		LocalOrigins: opts.LocalOrigins, Home: opts.Home, Theme: opts.Theme, TimeZone: opts.TimeZone, Window: opts.Window,
		DisableDomainWhitelist: opts.DisableDomainWhitelist,
	}, "tunnel-opened")
	return err
}

// CloseTunnel closes one tunnel window without stopping the host process.
func (h *Host) CloseTunnel(tunnelID string) error {
	_, err := h.commandStruct(command{Cmd: "tunnel-close", Identity: tunnelID}, "tunnel-closed")
	return err
}

func (h *Host) OpenTunnelTab(tunnelID, tunnelName, site, url, status string, opts TabOptions) error {
	_, err := h.commandStruct(command{
		Cmd: "tunnel-open-tab", SiteID: opts.SiteID, PermissionOrigin: opts.PermissionOrigin, Identity: tunnelID, TunnelName: tunnelName, Site: site, URL: url, Status: status,
		AllowHosts: opts.AllowHosts, KeepLogin: opts.KeepLogin, Permissions: opts.Permissions,
		AllowWebRTC: opts.AllowWebRTC, AllowExternal: opts.AllowExternal,
		LocalOrigins: opts.LocalOrigins, Home: opts.Home, Theme: opts.Theme, TimeZone: opts.TimeZone, Window: opts.Window,
		DisableDomainWhitelist: opts.DisableDomainWhitelist,
	}, "tab-opened")
	return err
}

// UpdateTabPolicy updates an open tab's host whitelist in place.
func (h *Host) UpdateTabPolicy(tunnelID, site string, allowHosts []string) error {
	_, err := h.commandStruct(command{Cmd: "tab-policy", Identity: tunnelID, Site: site, AllowHosts: allowHosts}, "tab-policy-updated")
	return err
}

// UpdateTunnelPolicy replaces the whitelist, local origins and start page
// content and domain whitelist switch of every tab in one tunnel browser.
func (h *Host) UpdateTunnelPolicy(tunnelID string, allowHosts, localOrigins []string, home browserprotocol.HomeData, disableDomainWhitelist bool) error {
	_, err := h.commandStruct(command{
		Cmd: "tunnel-policy", Identity: tunnelID, AllowHosts: allowHosts,
		LocalOrigins: localOrigins, Home: home, DisableDomainWhitelist: disableDomainWhitelist,
	}, "tunnel-policy-updated")
	return err
}

// UpdateTabPermissions reports any peers established before a revocation.
func (h *Host) UpdateTabPermissions(tunnelID, siteID, origin string, permissions []string, webRTC bool) (bool, error) {
	e, err := h.commandStruct(command{Cmd: "tab-permissions", Identity: tunnelID, SiteID: siteID, PermissionOrigin: origin, Permissions: permissions, AllowWebRTC: webRTC}, "tab-permissions-updated")
	return e.ActivePeers, err
}

func (h *Host) UpdateTunnelStatus(tunnelID, status string) error {
	_, err := h.commandStruct(command{Cmd: "tunnel-status", Identity: tunnelID, Status: status}, "status-updated")
	return err
}

// UpdateTheme applies the manager's theme to this host. An independent host
// has one bound browser ID; an unbound legacy host updates all its windows.
func (h *Host) UpdateTheme(theme string) error {
	return h.UpdateTunnelTheme(h.instanceID, theme)
}

func (h *Host) UpdateTunnelTheme(tunnelID, theme string) error {
	_, err := h.commandStruct(command{Cmd: "tunnel-theme", Identity: tunnelID, Theme: theme}, "theme-updated")
	return err
}

func (h *Host) RestoreTunnelTabs(tunnelID string, tabs []browserprotocol.RestoreTab) error {
	_, err := h.commandStruct(command{Cmd: "session-restore", Identity: tunnelID, RestoreTabs: tabs}, "session-restored")
	return err
}

// ShowSessionPrompt displays the session recovery card inside the browser.
func (h *Host) ShowSessionPrompt(tunnelID string, count int) error {
	_, err := h.commandStruct(command{Cmd: "session-prompt", Identity: tunnelID, Count: count}, "session-prompt-shown")
	return err
}

func (h *Host) FinishSessionPrompt(tunnelID string) error {
	_, err := h.commandStruct(command{Cmd: "session-prompt-done", Identity: tunnelID}, "session-prompt-done")
	return err
}

// ShowCredentialResult displays a short success/failure notice in the tunnel
// browser's status bar after a save-password request.
func (h *Host) ShowCredentialResult(tunnelID string, ok bool, message string) error {
	_, err := h.commandStruct(command{
		Cmd: "credential-result", Identity: tunnelID, OK: ok, Message: message,
	}, "credential-result-shown")
	return err
}

func (h *Host) CloseTab(tunnelID, site string) error {
	_, err := h.commandStruct(command{Cmd: "tab-close", Identity: tunnelID, Site: site}, "tab-closed")
	return err
}

func (h *Host) ActivateTab(tunnelID, site string) error {
	_, err := h.commandStruct(command{Cmd: "tab-activate", Identity: tunnelID, Site: site}, "tab-activated")
	return err
}

func (h *Host) NavigateAction(tunnelID, action string) error {
	_, err := h.commandStruct(command{Cmd: action, Identity: tunnelID}, "navigated")
	return err
}

// TunnelStates reports asynchronous tunnel/tab state updates.
func (h *Host) TunnelStates() <-chan TunnelState {
	return h.states
}

// Prompts reports unknown-domain requests awaiting a management decision.
func (h *Host) Prompts() <-chan DomainPrompt {
	return h.prompts
}

// Choices reports button clicks from the in-browser authorization card.
func (h *Host) Choices() <-chan DomainChoice {
	return h.choices
}

// SessionChoices reports button clicks from the in-browser session card.
func (h *Host) SessionChoices() <-chan SessionChoice {
	return h.sessionChoices
}

func (h *Host) AddSiteRequests() <-chan AddSiteRequest {
	return h.addSiteRequests
}

// CredentialSaves reports explicit Save clicks from the in-browser password bar.
func (h *Host) CredentialSaves() <-chan CredentialSave {
	return h.credentialSaves
}

// ResolveDomainPrompt applies "allow-once", "allow-always" or "deny" to a
// pending navigation. Persisting the permanent whitelist is the caller's job.
func (h *Host) ResolveDomainPrompt(prompt DomainPrompt, decision string) error {
	_, err := h.commandStruct(command{
		Cmd:      "domain-decision",
		Identity: prompt.TunnelID,
		TabID:    prompt.TabID,
		Site:     prompt.TabName,
		URL:      prompt.URL,
		Decision: decision,
	}, "domain-decided")
	return err
}

// Close asks the child to shut down, then force-kills it if needed.
func (h *Host) Close() {
	h.once.Do(func() {
		if err := h.request("shutdown", "", "", "", "closed"); err == nil {
			select {
			case <-h.exited:
				return
			case <-time.After(10 * time.Second):
			}
		}
		h.kill()
	})
}

// Closing the pipe also interrupts a write already blocked in the OS. Never
// take the command mutex here: the writer owns it until that write returns.
func (h *Host) closeInput() {
	if !h.disconnected.Swap(true) && h.stdin != nil {
		_ = h.stdin.Close()
	}
}

func (h *Host) kill() {
	if h.cmd != nil && h.cmd.Process != nil && h.cmd.Process.Pid > 0 {
		_ = h.cmd.Process.Kill()
	}
	h.closeInput()
}
