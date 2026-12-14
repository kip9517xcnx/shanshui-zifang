//go:build windows

package browserclient

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/coder/websocket"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
	"golang.org/x/sys/windows"
)

// Resolve the fixture hostname inside the route only. The reserved .test
// origin has no public destination even if a browser tries a direct lookup.
type standaloneTestRoute struct {
	target   string
	dials    atomic.Int64
	attempts chan string
}

func (r *standaloneTestRoute) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	select {
	case r.attempts <- address:
	default:
	}
	if address != "shanshui-fixture.test:443" {
		return nil, fmt.Errorf("unknown fixture address %q", address)
	}
	r.dials.Add(1)
	return (&net.Dialer{}).DialContext(ctx, network, r.target)
}

func assertStandaloneProcessTrees(t *testing.T, roots ...int) {
	t.Helper()
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(snapshot)
	var entries []windows.ProcessEntry32
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		entries = append(entries, entry)
	}
	if err != windows.ERROR_NO_MORE_FILES {
		t.Fatal(err)
	}
	for _, root := range roots {
		owned := map[uint32]bool{uint32(root): true}
		for changed := true; changed; {
			changed = false
			for _, p := range entries {
				if owned[p.ParentProcessID] && !owned[p.ProcessID] {
					owned[p.ProcessID] = true
					changed = true
				}
			}
		}
		gecko := false
		for _, p := range entries {
			if !owned[p.ProcessID] {
				continue
			}
			name := strings.ToLower(windows.UTF16ToString(p.ExeFile[:]))
			if name == "msedgewebview2.exe" {
				t.Fatal("browser launched a WebView2 renderer", root, p.ProcessID)
			}
			if name == "mullvadbrowser.exe" {
				gecko = true
			}
		}
		if !gecko {
			t.Fatal("browser process tree has no Gecko engine", root)
		}
	}
}

// Run the shipped browser entry point twice with the same proxy and origin.
// The fixture reports what a real web document can see in each profile.
func TestStandaloneBrowsersSharingRoute(t *testing.T) {
	exe := os.Getenv("SHANSHUI_TEST_STANDALONE_EXE")
	if exe == "" {
		t.Skip("requires built shanshui-browser.exe and a verified Gecko runtime")
	}
	t.Setenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", filepath.Join(t.TempDir(), "no-webview2"))
	const host = "shanshui-fixture.test"
	const base = "https://" + host
	type observation struct {
		Path, Cookie, Stored, Session string
		PeerConnectionBlocked         bool
	}
	reports := make(chan observation, 16)
	requests := make(chan string, 128)
	var offlineHits atomic.Int64
	gate := make(chan struct{})
	opened := make(chan struct{}, 1)
	interrupted := make(chan struct{}, 1)
	liveOpened := make(chan struct{}, 1)
	liveClosed := make(chan struct{}, 1)
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case requests <- r.Method + " " + r.URL.RequestURI():
		default:
		}
		if r.URL.Path == "/live" {
			conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: []string{host}})
			if err != nil {
				return
			}
			defer conn.CloseNow()
			if _, _, err := conn.Read(r.Context()); err != nil {
				return
			}
			liveOpened <- struct{}{}
			_, _, _ = conn.Read(r.Context())
			liveClosed <- struct{}{}
			return
		}
		if r.URL.Path == "/await-disconnect" {
			opened <- struct{}{}
			select {
			case <-gate:
			case <-r.Context().Done():
				interrupted <- struct{}{}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/report" {
			var obs observation
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&obs); err != nil {
				http.Error(w, "invalid report", 400)
				return
			}
			reports <- obs
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/offline") {
			offlineHits.Add(1)
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprint(w, `<!doctype html><title>Fixture</title><script>
const before = {path:location.pathname, cookie:document.cookie, stored:localStorage.getItem('profile') || '', session:sessionStorage.getItem('profile') || ''};
try { const peer = new RTCPeerConnection({iceServers: []}); peer.close(); before.peerConnectionBlocked = false; }
catch { before.peerConnectionBlocked = true; }
if (location.pathname === '/seed-a' || location.pathname === '/seed-b') {
 const id = location.pathname.slice(-1); document.cookie = 'profile='+id+'; path=/; max-age=3600'; localStorage.setItem('profile',id); sessionStorage.setItem('profile',id);
}
fetch('/report', {method:'POST',body:JSON.stringify(before)});
if (location.pathname === '/read-a') {
 fetch('/await-disconnect').finally(() => fetch('/offline-from-open-page')).catch(() => {});
 const socket = new WebSocket('wss://'+location.host+'/live'); socket.onopen = () => socket.send('profile-a');
}
</script>`)
	}))
	defer origin.Close()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	route := &standaloneTestRoute{target: origin.Listener.Addr().String(), attempts: make(chan string, 128)}
	proxy := httpproxy.New(httpproxy.Options{Dialer: route, Allow: func(h string) bool { return h == host }})
	go func() { _ = proxy.Serve(listener) }()
	defer proxy.Close()
	root := t.TempDir()
	var stateMu sync.Mutex
	states := map[*Host]TunnelState{}
	type diagnostics struct {
		label  string
		host   *Host
		states []TunnelState
		logs   []string
	}
	var instances []*diagnostics
	generation := map[string]int{}
	var dumpOnce sync.Once
	dump := func() {
		t.Helper()
		dumpOnce.Do(func() {
			t.Logf("standalone fixture root=%s route dials=%d offline hits=%d", root, route.dials.Load(), offlineHits.Load())
			for len(route.attempts) > 0 {
				t.Logf("route dial %s", <-route.attempts)
			}
			for len(requests) > 0 {
				t.Logf("fixture request %s", <-requests)
			}
			stateMu.Lock()
			defer stateMu.Unlock()
			for _, instance := range instances {
				if h := instance.host; h != nil {
					t.Logf("%s pid=%d alive=%v exit=%v prompts=%d pending events=%d", instance.label, h.PID(), h.Alive(), h.ExitError(), len(h.prompts), len(h.events))
				}
				for _, state := range instance.states {
					t.Logf("%s state %+v", instance.label, state)
				}
				for _, line := range instance.logs {
					t.Logf("%s stderr %s", instance.label, line)
				}
			}
		})
	}
	// Trust exactly the local test server's certificate for the fixture name
	// in the two disposable profiles. Keep Gecko's HTTPS-only defaults.
	fingerprint := fmt.Sprintf("% X", sha256.Sum256(origin.Certificate().Raw))
	for _, id := range []string{"browser-A", "browser-B"} {
		dir := filepath.Join(root, id, "mullvad", "persistent")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		entry := host + ":443:\tOID.2.16.840.1.101.3.4.2.1\t" + strings.ReplaceAll(fingerprint, " ", ":") + "\t\n"
		if err := os.WriteFile(filepath.Join(dir, "cert_override.txt"), []byte(entry), 0600); err != nil {
			t.Fatal(err)
		}
	}
	options := TabOptions{KeepLogin: true, AllowExternal: true, AllowHosts: []string{host}}
	start := func(id string) *Host {
		t.Helper()
		generation[id]++
		instance := &diagnostics{label: fmt.Sprintf("%s#%d", id, generation[id])}
		stateMu.Lock()
		instances = append(instances, instance)
		stateMu.Unlock()
		h, err := StartWithOptions(exe, Options{InstanceID: id, UserData: filepath.Join(root, id), ProxyAddr: listener.Addr().String(), OnLog: func(line string) {
			stateMu.Lock()
			instance.logs = append(instance.logs, line)
			if len(instance.logs) > 60 {
				instance.logs = instance.logs[len(instance.logs)-60:]
			}
			stateMu.Unlock()
		}})
		if err != nil {
			dump()
			t.Fatal(id, err)
		}
		stateMu.Lock()
		instance.host = h
		stateMu.Unlock()
		t.Cleanup(h.Close)
		t.Cleanup(func() {
			if t.Failed() {
				dump()
			}
		})
		go func() {
			for state := range h.TunnelStates() {
				stateMu.Lock()
				instance.states = append(instance.states, state)
				if len(instance.states) > 60 {
					instance.states = instance.states[len(instance.states)-60:]
				}
				if state.URL != "" {
					states[h] = state
				}
				stateMu.Unlock()
			}
		}()
		if err := h.OpenTunnelWithOptions(id, id, "connected", options); err != nil {
			t.Fatal(id, err)
		}
		return h
	}
	site := func(h *Host, id, path string) {
		t.Helper()
		if err := h.OpenTunnelTab(id, id, path, base+path, "connected", options); err != nil {
			t.Fatal(path, err)
		}
	}
	check := func(path, marker string) {
		t.Helper()
		select {
		case got := <-reports:
			if !got.PeerConnectionBlocked {
				t.Fatalf("default WebRTC policy did not block peer connections on fixture %s", path)
			}
			cookie := ""
			if marker != "" {
				cookie = "profile=" + marker
			}
			if got.Path != path || got.Stored != marker || got.Cookie != cookie || got.Session != "" {
				t.Fatalf("%s: unexpected profile data %+v", path, got)
			}
		case <-time.After(35 * time.Second):
			dump()
			t.Fatalf("no page report for %s (fixture route dials: %d)", path, route.dials.Load())
		}
	}
	a := start("browser-A")
	site(a, "browser-A", "/seed-a")
	check("/seed-a", "")
	b := start("browser-B")
	if a.PID() == b.PID() {
		t.Fatal("browser instances reused the same process")
	}
	site(b, "browser-B", "/seed-b")
	check("/seed-b", "")
	assertStandaloneProcessTrees(t, a.PID(), b.PID())
	for _, h := range []*Host{a, b} {
		for _, want := range []bool{true, false} {
			added, err := h.ImportPassword(h.instanceID, base, "fixture-user", "fixture-password")
			if err != nil || added != want {
				t.Fatalf("%s password import: added=%v want=%v err=%v", h.instanceID, added, want, err)
			}
		}
	}
	site(a, "browser-A", "/read-a")
	check("/read-a", "a")
	deadline := time.Now().Add(10 * time.Second)
	for {
		stateMu.Lock()
		state := states[a]
		stateMu.Unlock()
		if state.URL == base+"/read-a" && !state.Loading {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("browser did not finish loading before disconnect", state)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-opened:
	case <-time.After(10 * time.Second):
		t.Fatal("live page did not start the disconnect probe")
	}
	select {
	case <-liveOpened:
	case <-time.After(10 * time.Second):
		t.Fatal("authorized page did not establish its WebSocket")
	}
	if err := a.UpdateTunnelStatus("browser-A", "stopped"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-interrupted:
	case <-time.After(8 * time.Second):
		t.Fatal("disconnect left a live HTTPS stream open")
	}
	select {
	case <-liveClosed:
	case <-time.After(8 * time.Second):
		t.Fatal("disconnect left a live WebSocket open")
	}
	close(gate)
	// The proxy remains healthy. A's disconnected browser must block even a
	// previously authorized origin while B continues to use that same route.
	if err := a.OpenTunnelTab("browser-A", "browser-A", "offline", base+"/offline", "stopped", options); err == nil {
		t.Fatal("offline browser accepted external navigation")
	}
	site(b, "browser-B", "/read-b")
	check("/read-b", "b")
	if offlineHits.Load() != 0 {
		t.Fatal("disconnected browser made a network request")
	}
	if err := a.UpdateTunnelStatus("browser-A", "connected"); err != nil {
		t.Fatal(err)
	}
	site(a, "browser-A", "/reconnected")
	check("/reconnected", "a")
	a.Close()
	site(b, "browser-B", "/after-a-close")
	check("/after-a-close", "b")
	a = start("browser-A")
	if err := a.ShowSessionPrompt("browser-A", 1); err != nil {
		t.Fatal(err)
	}
	if err := a.FinishSessionPrompt("browser-A"); err != nil {
		t.Fatal(err)
	}
	row := browserprotocol.RestoreTab{TabSnapshot: browserprotocol.TabSnapshot{Name: "restored", URL: base + "/reopen-a", KeepLogin: true}, PermissionOrigin: base}
	if err := a.RestoreTunnelTabs("browser-A", []browserprotocol.RestoreTab{row}); err != nil {
		t.Fatal(err)
	}
	check("/reopen-a", "a")
	// Ephemeral tabs get a fresh private profile even when the same preset
	// name is opened twice, and leave the persistent profile intact.
	local := httptest.NewServer(origin.Config.Handler)
	defer local.Close()
	private := options
	private.KeepLogin = false
	private.LocalOrigins = []string{local.URL}
	for _, path := range []string{"/seed-a", "/reopened-private"} {
		if err := a.OpenTunnelTab("browser-A", "browser-A", "temporary", local.URL+path, "connected", private); err != nil {
			t.Fatal(err)
		}
		check(path, "")
		if err := a.CloseTab("browser-A", "temporary"); err != nil {
			t.Fatal(err)
		}
	}
}
