//go:build windows

package browserhost

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

func TestStandaloneCommandRejectsMissingInstance(t *testing.T) {
	for _, args := range [][]string{nil, {"--instance"}, {"--instance", ""}, {"--instance", "A", "extra"}, {"--browserhost-control"}, {"--unknown", "A"}} {
		var out, stderr bytes.Buffer
		code := RunStandaloneCommand(args, strings.NewReader(""), &out, &stderr)
		if code != 2 || stderr.Len() == 0 || out.Len() != 0 {
			t.Errorf("args=%v code=%d stdout=%q stderr=%q", args, code, out.String(), stderr.String())
		}
	}
}

func standaloneFixture(t *testing.T, id string) (*standaloneBrowser, *standaloneTab) {
	t.Helper()
	policy, err := NewNavigationPolicyWithHosts("https://site.test/", []string{"assets.test"})
	if err != nil {
		t.Fatal(err)
	}
	row := &standaloneTab{id: "t2", name: "站点", context: "1", siteID: "site", entry: "https://site.test/", policy: policy, allowExternal: true, profile: &standaloneProfile{key: "persistent"}, keep: true}
	b := &standaloneBrowser{id: id, ctx: t.Context(), status: "connected", out: io.Discard, policy: PageOptions{AllowExternal: true}, tabs: []*standaloneTab{row}, active: row}
	return b, row
}

func TestStandaloneControlPinsIdentity(t *testing.T) {
	b, _ := standaloneFixture(t, "A")
	for _, cmd := range []controlCommand{{Cmd: "tunnel-status", Identity: "B", Status: "local"}, {Cmd: "tunnel-status", Status: "local"}, {Cmd: "shutdown", Identity: "B"}, {Cmd: "ping", Identity: "B"}} {
		if _, err := b.command(cmd); err == nil {
			t.Fatalf("accepted foreign or missing identity for %s", cmd.Cmd)
		}
	}
	if b.status != "connected" {
		t.Fatal("foreign command changed live state")
	}
	if ev, err := b.command(controlCommand{Cmd: "ping"}); err != nil || ev.TunnelID != "A" {
		t.Fatalf("scoped ping %+v %v", ev, err)
	}
}

func TestStandalonePasswordImportReadyUsesLivePersistentTabs(t *testing.T) {
	b, site := standaloneFixture(t, "A")
	check := controlCommand{Cmd: "check-password-import", Identity: b.id}
	for _, id := range []string{"", "B"} {
		if _, err := b.command(controlCommand{Cmd: check.Cmd, Identity: id}); err == nil {
			t.Fatal("allowed readiness check outside this instance")
		}
	}
	assertReady := func(want bool) {
		t.Helper()
		reply, err := b.command(check)
		if err != nil || reply.Event != "password-import-ready" || reply.TunnelID != b.id || reply.OK != want {
			t.Fatalf("readiness = %+v, %v, want %v", reply, err, want)
		}
		if reply.URL != "" || reply.TabName != "" || len(reply.Tabs) != 0 || reply.Username != "" || reply.Password != "" || b.dirty {
			t.Fatal("readiness probe disclosed details or changed browser state")
		}
	}
	site.url = "https://example.test/"
	assertReady(false) // No persistent profile.
	b.profiles = map[string]*standaloneProfile{"persistent": site.profile}
	home := &standaloneTab{profile: site.profile, home: true, keep: true, url: site.url}
	b.active = home
	b.tabs = []*standaloneTab{home}
	assertReady(false)
	private := &standaloneTab{profile: &standaloneProfile{key: "temporary"}, url: site.url}
	b.tabs = append(b.tabs, private)
	assertReady(false)
	private.keep = true
	assertReady(false) // A different profile cannot satisfy the check.
	b.tabs = append(b.tabs, site)
	site.keep = false
	assertReady(false)
	site.keep = true
	site.url = "about:blank"
	assertReady(false)
	site.url = "https://example.test/"
	assertReady(true) // A background tab is sufficient, even while Home is active.
	b.tabs = []*standaloneTab{home}
	assertReady(false)
	if _, err := b.command(controlCommand{Cmd: "import-password", Identity: b.id}); err == nil || !strings.Contains(err.Error(), "保留登录") {
		t.Fatalf("write accepted a prior readiness result after the site closed: %v", err)
	}
}

func TestStandaloneNavigationPolicyAndProfileBoundary(t *testing.T) {
	a, tab := standaloneFixture(t, "A")
	b, other := standaloneFixture(t, "B")
	tab.approved = "https://unlisted.test/exact"
	if _, err := a.command(controlCommand{Cmd: "tunnel-policy", Identity: "A", AllowHosts: []string{"images.test"}, LocalOrigins: []string{"http://127.0.0.1:8001"}}); err != nil {
		t.Fatal(err)
	}
	get := func(address string) mullvadRequest { return mullvadRequest{URL: address, Method: "GET"} }
	if tab.approved != "" || !a.policy.AllowExternal || !tab.allowExternal {
		t.Fatal("policy update retained a one-use grant or disabled external prompts")
	}
	if a.tabFor(other.profile, tab.context) != nil || b.tabFor(tab.profile, other.context) != nil || a.tabFor(tab.profile, tab.context) != tab {
		t.Fatal("Gecko context ID collision crossed a profile boundary")
	}
	if !a.authorize(tab, get("https://images.test/item"), false) || b.authorize(other, get("https://images.test/item"), false) {
		t.Fatal("origin rules crossed browser instances")
	}
	a.updateStatus("local")
	if !a.authorize(tab, get("http://127.0.0.1:8001/ok"), true) || a.authorize(tab, get("http://127.0.0.1:8002/other"), true) || a.authorize(tab, get("https://site.test/"), false) {
		t.Fatal("local browser did not enforce exact local origins")
	}
	tab.approved = "https://once.test/"
	a.updateStatus("stopped")
	if tab.approved != "" || a.authorize(tab, get("http://127.0.0.1:8001/ok"), false) || !b.authorize(other, get("https://site.test/"), true) {
		t.Fatal("disconnect must block only its own browser")
	}
	other.home = true
	if b.authorize(other, get("https://site.test/"), false) || b.authorize(nil, get("https://site.test/"), true) {
		t.Fatal("unbound and home contexts may not navigate the web")
	}
}

func TestStandaloneLocalTargetsRequireCurrentExactOrigin(t *testing.T) {
	b, tab := standaloneFixture(t, "local-policy")
	const site = "http://127.0.0.1:8001"
	var err error
	tab.policy, err = NewNavigationPolicy(site)
	if err != nil {
		t.Fatal(err)
	}
	command := controlCommand{Identity: b.id, Cmd: "tunnel-policy", LocalOrigins: []string{site}, DisableDomainWhitelist: true}
	if _, err := b.command(command); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"connected", "local"} {
		b.updateStatus(status)
		if !b.routeAllows(tab, site+"/page") || b.routeAllows(tab, "https://127.0.0.1:8001/") || b.routeAllows(tab, "http://127.0.0.1:8002/") || b.routeAllows(tab, "http://service.localhost/") || b.routeAllows(tab, "http://169.254.1.1/") {
			t.Fatalf("incorrect origin boundary in %s mode", status)
		}
	}
	command.LocalOrigins = nil
	if _, err := b.command(command); err != nil {
		t.Fatal(err)
	}
	for _, resource := range []bool{false, true} {
		if b.authorize(tab, mullvadRequest{URL: site + "/page", Method: "GET"}, resource) {
			t.Fatal("removing the configured forward retained access through its original tab")
		}
	}
}

func TestStandaloneDomainPromptAndOneUseGET(t *testing.T) {
	b, tab := standaloneFixture(t, "A")
	addr := "https://other.test/path?q=1"
	get := mullvadRequest{Method: "GET", URL: addr}
	if b.authorize(tab, get, true) || tab.panel.Kind != "domain" || tab.panel.URL != addr {
		t.Fatal("unlisted document bypassed its prompt")
	}
	if b.authorize(tab, mullvadRequest{Method: "GET", URL: "https://third.test/"}, true) || tab.panel.URL != addr {
		t.Fatal("pending approval was replaced by another page")
	}
	tab.panel = standalonePanel{}
	tab.approved = addr + "#section"
	if b.authorize(tab, get, false) || !b.authorize(tab, get, true) || tab.approved != "" || b.authorize(tab, get, true) {
		t.Fatal("one-use GET escaped its document, was lost to a resource, or was replayed")
	}
	for _, r := range []mullvadRequest{{Method: "GET", URL: addr + "0"}, {Method: "POST", URL: addr}} {
		tab.panel = standalonePanel{}
		tab.approved = addr
		if b.authorize(tab, r, true) || tab.approved != "" {
			t.Fatalf("reused grant for %+v", r)
		}
		if r.Method == "POST" && tab.panel.Kind != "blocked" {
			t.Fatal("cannot reissue POST as a domain-prompt GET")
		}
	}
	tab.panel = standalonePanel{}
	tab.url = addr
	if err := b.navigation(tab, "reload"); err != nil || tab.panel.Kind != "domain" {
		t.Fatal("reload bypassed one-time authorization", err)
	}
}

func TestStandaloneDomainDecisionTargetsDuplicateByID(t *testing.T) {
	b, original := standaloneFixture(t, "A")
	original.panel = standalonePanel{Kind: "domain", URL: "https://other.test/path", Host: "other.test"}
	duplicate := *original
	duplicate.id, duplicate.context = "t3", "duplicate"
	b.tabs = append(b.tabs, &duplicate)
	decision := controlCommand{Identity: b.id, Cmd: "domain-decision", Site: original.name, URL: original.panel.URL, Decision: "deny"}
	if _, err := b.command(decision); err == nil {
		t.Fatal("a legacy decision must not select between identical pending tabs")
	}
	decision.TabID = "closed-id"
	if _, err := b.command(decision); err == nil {
		t.Fatal("a stale tab ID must not fall back to matching by name")
	}
	decision.TabID = duplicate.id
	if _, err := b.command(decision); err != nil {
		t.Fatal(err)
	}
	if original.panel.Kind != "domain" || duplicate.panel.Kind != "blocked" {
		t.Fatalf("original=%s duplicate=%s", original.panel.Kind, duplicate.panel.Kind)
	}
}

func TestStandaloneWebSocketResources(t *testing.T) {
	b, tab := standaloneFixture(t, "A")
	request := func(address string) mullvadRequest { return mullvadRequest{Method: "GET", URL: address} }
	tab.approved = "https://other.test/"
	if !b.authorize(tab, request("wss://site.test/socket"), false) || !b.authorize(tab, request("wss://assets.test/socket"), false) {
		t.Fatal("authorized WebSocket origin was blocked")
	}
	if b.authorize(tab, request("wss://other.test/"), false) || tab.approved != "https://other.test/" || tab.panel.Kind != "" {
		t.Fatal("WebSocket used a document grant or displayed a domain prompt")
	}
	tab.policy.SetLocalOrigins([]string{"http://127.0.0.1:8001"})
	b.updateStatus("local")
	if !b.authorize(tab, request("ws://127.0.0.1:8001/socket"), false) || b.authorize(tab, request("ws://127.0.0.1:8002/socket"), false) || b.authorize(tab, request("wss://site.test/socket"), false) {
		t.Fatal("WebSocket escaped the exact local-origin boundary")
	}
	b.updateStatus("stopped")
	if b.authorize(tab, request("ws://127.0.0.1:8001/socket"), false) {
		t.Fatal("offline WebSocket request was allowed")
	}
	b.updateStatus("connected")
	tab.home = true
	if b.authorize(tab, request("wss://site.test/socket"), false) || b.authorize(nil, request("wss://site.test/socket"), false) {
		t.Fatal("unbound and internal contexts opened sockets")
	}
}

func TestStandaloneSnapshotRetainsPendingAndUncommittedTabs(t *testing.T) {
	b, tab := standaloneFixture(t, "A")
	var buf bytes.Buffer
	b.out = &buf
	home := &standaloneTab{home: true}
	b.tabs = []*standaloneTab{home}
	b.active = home
	b.rememberWindow()
	if strings.Contains(buf.String(), "tabs-snapshot") {
		t.Fatal("home-only close wiped the saved session")
	}
	buf.Reset()
	saved := browserprotocol.RestoreTab{TabSnapshot: browserprotocol.TabSnapshot{Name: "saved", URL: "https://saved.test/path#section"}}
	if err := b.restore([]browserprotocol.RestoreTab{saved}); err != nil {
		t.Fatal(err)
	}
	if err := b.restore([]browserprotocol.RestoreTab{saved, saved}); err != nil || len(b.pendingRestore) != 1 {
		t.Fatal("retry duplicated pending rows", err)
	}
	b.tabs = append(b.tabs, tab)
	b.snapshot()
	var ev controlEvent
	if err := json.Unmarshal(buf.Bytes(), &ev); err != nil || ev.Event != "tabs-snapshot" || ev.TunnelID != "A" || len(ev.Tabs) != 2 || ev.Tabs[0].URL != tab.entry || ev.Tabs[1] != saved.TabSnapshot {
		t.Fatalf("partial restore discarded rows: %+v %v", ev, err)
	}
	buf.Reset()
	b.pendingRestore = nil
	b.failedRestore = []restoreFailure{{saved: saved}}
	b.snapshot()
	if err := json.Unmarshal(buf.Bytes(), &ev); err != nil || !slices.Contains(ev.Tabs, saved.TabSnapshot) {
		t.Fatal("failed restore lost the previous record")
	}
	buf.Reset()
	b.failedRestore = nil
	b.sessionRecorded = true
	b.tabs = []*standaloneTab{home}
	b.snapshot()
	ev = controlEvent{}
	if err := json.Unmarshal(buf.Bytes(), &ev); err != nil || ev.Event != "tabs-snapshot" || len(ev.Tabs) != 0 {
		t.Fatalf("closing last recorded tab failed to clear the session: %+v %v", ev, err)
	}
}

func TestStandaloneFailedRestoreIsScopedAndRetryable(t *testing.T) {
	b, home := standaloneFixture(t, "restore")
	home.home = true
	var output bytes.Buffer
	b.out = &output
	saved := browserprotocol.RestoreTab{
		TabSnapshot:      browserprotocol.TabSnapshot{Name: "站点", URL: "https://example.test/detail?id=12#section", SiteID: "gone", KeepLogin: true},
		PermissionOrigin: "invalid", Permissions: []string{"camera"}, AllowWebRTC: true,
	}
	if err := b.restore([]browserprotocol.RestoreTab{saved, saved}); err != nil {
		t.Fatal(err)
	}
	b.restoreNext()
	b.restoreNext()
	if len(b.failedRestore) != 2 || b.failedRestore[0].ID == b.failedRestore[1].ID || len(b.tabs) != 1 {
		t.Fatal("failed duplicate URLs need independent actions and no phantom browser tabs")
	}
	data, err := json.Marshal(b.failedRestore)
	if err != nil || !bytes.Contains(data, []byte("example.test/detail")) || bytes.Contains(data, []byte("?id=")) || bytes.Contains(data, []byte("camera")) {
		t.Fatalf("unexpected recovery details %s, %v", data, err)
	}
	first, second := b.failedRestore[0].ID, b.failedRestore[1].ID
	message := standaloneMessage{ManagementEvent: mullvad.ManagementEvent{Type: "standalone-action"}, Action: "retry-restore", ID: second}
	if err := b.action(&standaloneProfile{}, home, message); err != nil || len(b.pendingRestore) != 0 {
		t.Fatal("another profile accepted recovery", err)
	}
	b.updateStatus("stopped")
	if err := b.action(home.profile, home, message); err != nil || len(b.pendingRestore) != 0 {
		t.Fatal("started a disconnected recovery", err)
	}
	b.updateStatus("connected")
	for range 2 {
		if err := b.action(home.profile, home, message); err != nil {
			t.Fatal(err)
		}
	}
	if len(b.pendingRestore) != 1 || len(b.failedRestore) != 1 || b.failedRestore[0].ID != first {
		t.Fatal("stale retry reopened or consumed the wrong copy")
	}
	retry := b.pendingRestore[0]
	if retry.TabSnapshot != saved.TabSnapshot || retry.PermissionOrigin != "" || len(retry.Permissions) > 0 || retry.AllowWebRTC {
		t.Fatal("retry changed the address or retained the missing site's grants")
	}
	output.Reset()
	message.Action, message.ID = "dismiss-restore", first
	if err := b.action(home.profile, home, message); err != nil {
		t.Fatal(err)
	}
	var ev controlEvent
	if err := json.Unmarshal(output.Bytes(), &ev); err != nil || ev.Event != "tabs-snapshot" || len(ev.Tabs) != 1 || ev.Tabs[0] != saved.TabSnapshot {
		t.Fatal("dismissal lost the other recovery target", err)
	}
}

func TestStandaloneRestoreHonorsCurrentGrants(t *testing.T) {
	b, _ := standaloneFixture(t, "restore")
	saved := browserprotocol.RestoreTab{
		TabSnapshot:      browserprotocol.TabSnapshot{SiteID: "preset", Name: "old name", URL: "https://example.test/history", KeepLogin: true},
		PermissionOrigin: "https://example.test:443", Permissions: []string{"camera", "microphone"}, AllowWebRTC: true,
	}
	b.policy.Home.Bookmarks = []browserprotocol.HomeLink{
		{URL: "https://example.test/", Site: &browserprotocol.SiteSettings{ID: "preset", Permissions: []string{"camera"}}},
	}
	r := b.retrySettings(saved)
	if r.KeepLogin || r.AllowWebRTC || !slices.Equal(r.Permissions, []string{"camera"}) {
		t.Fatalf("retry ignored current site settings: %+v", r)
	}
	b.pendingRestore = []browserprotocol.RestoreTab{saved}
	b.failedRestore = []restoreFailure{{saved: saved}}
	if _, err := b.command(controlCommand{Cmd: "tab-permissions", Identity: b.id, SiteID: saved.SiteID, PermissionOrigin: "https://changed.test:443", Permissions: []string{"camera"}, AllowWebRTC: true}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []browserprotocol.RestoreTab{b.pendingRestore[0], b.failedRestore[0].saved} {
		if r.PermissionOrigin != "" || len(r.Permissions) > 0 || r.AllowWebRTC {
			t.Fatal("origin change kept old grants for a pending or failed tab")
		}
	}
}
