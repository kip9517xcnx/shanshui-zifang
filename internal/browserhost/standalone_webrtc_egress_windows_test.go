//go:build windows

package browserhost

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

type webRTCEgressReport struct {
	Phase          string
	OfflineBlocked bool
	Results        []struct {
		Error      string
		Configured bool
		Offer      bool
		Reflexive  bool
		Candidates int
	}
}

// One real document exercises permission changes and a full route interruption.
// Keep the browser's direct-ICE positive control in a separate, disposable profile.
func TestStandaloneGeckoWebRTCProxyOnlyEgress(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")

	probes := startLocalSTUNProbes(t)
	const host = "rtc-egress-fixture.test"
	const stunHost = "rtc-stun-fixture.test"
	var servers []string
	interfaces := make(map[int]bool)
	for _, probe := range probes {
		interfaces[probe.ifIndex] = true
		servers = append(servers, probe.url)
	}
	servers = append(servers, fmt.Sprintf("stun:%s:%d", stunHost, probes[0].port))
	t.Logf("local STUN observers: %d interfaces, %d address-family targets", len(interfaces), len(probes))
	encoded, err := json.Marshal(servers)
	if err != nil {
		t.Fatal(err)
	}
	reports := make(chan webRTCEgressReport, 8)
	granted := make(chan struct{})
	streamOpened := make(chan struct{}, 1)
	var resolverControl, offlineHits atomic.Int64
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/resolver-control":
			resolverControl.Add(1)
			io.WriteString(w, "<!doctype html><title>Resolver observation control</title>")
		case "/offline":
			offlineHits.Add(1)
			w.WriteHeader(http.StatusNoContent)
		case "/await-disconnect":
			select {
			case streamOpened <- struct{}{}:
			case <-r.Context().Done():
				return
			}
			<-r.Context().Done()
		case "/report":
			var report webRTCEgressReport
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&report); err != nil {
				http.Error(w, "invalid ICE report", http.StatusBadRequest)
				return
			}
			select {
			case reports <- report:
			case <-r.Context().Done():
				return
			}
			if report.Phase == "default" {
				select {
				case <-granted:
				case <-r.Context().Done():
					return
				}
			}
			w.WriteHeader(http.StatusNoContent)
		case "/protected", "/control":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, webRTCEgressPage, encoded)
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()
	var proxied atomic.Int64
	proxy, err := browserproxy.StartWithOptions(chain.DialerFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != host+":443" {
			return nil, fmt.Errorf("destination outside the test fixture")
		}
		proxied.Add(1)
		return (&net.Dialer{}).DialContext(ctx, "tcp", origin.Listener.Addr().String())
	}), false)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.SetHosts([]string{host})
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", proxy.Addr())

	local := httptest.NewServer(origin.Config.Handler)
	defer local.Close()
	localURL := strings.Replace(local.URL, "127.0.0.1", "localhost", 1)
	root := t.TempDir()
	profile := filepath.Join(root, "mullvad", "persistent")
	logPath := filepath.Join(root, "protected-dns.log")
	writeWebRTCEgressProfile(t, profile, logPath, stunHost, host, origin)
	b := standaloneBrowser{id: "rtc-proxy-egress", ctx: t.Context(), profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", root); err != nil {
		t.Fatal(err)
	}
	b.routeGate, err = browserproxy.NewRouteGate(b.engine.mullvadProxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer b.routeGate.Close()
	b.engine.mullvadProxyAddr = b.routeGate.Addr()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", Status: "connected", AllowExternal: true, AllowHosts: []string{host}, LocalOrigins: []string{localURL}}); err != nil {
		t.Fatal(err)
	}
	base := "https://" + host
	if err := b.openTab("WebRTC proxy egress", base+"/protected", PageOptions{KeepLogin: true, SiteID: "rtc-egress", PermissionOrigin: base}, false); err != nil {
		t.Fatal(err)
	}
	wait := func(label string, done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 35*time.Second); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
	}
	readPhase := func(phase string) webRTCEgressReport {
		t.Helper()
		wait(phase, func() bool { return len(reports) > 0 })
		report := <-reports
		if report.Phase != phase || len(report.Results) != len(servers) {
			t.Fatalf("expected %s for %d targets, got %s for %d", phase, len(servers), report.Phase, len(report.Results))
		}
		for i, result := range report.Results {
			if phase == "default" {
				if result.Error != "NotAllowedError" || result.Offer || result.Candidates != 0 {
					t.Fatalf("default policy, target %d: %+v", i, result)
				}
				continue
			}
			if !result.Offer || !result.Configured || result.Error != "" || (phase != "control" && result.Candidates != 0) {
				t.Fatalf("%s ICE target %d: %+v", phase, i, result)
			}
		}
		return report
	}
	checkProtected := func(phase string) {
		t.Helper()
		for i, probe := range probes {
			if n := probe.packets.Load(); n != 0 {
				t.Fatalf("%s: %s target %d saw %d direct packets", phase, probe.family, i, n)
			}
		}
		if offlineHits.Load() != 0 {
			t.Fatal("offline request reached the test server")
		}
		t.Logf("%s: zero direct STUN packets on %d local targets", phase, len(probes))
	}
	readPhase("default")
	checkProtected("default")
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tab-permissions", SiteID: "rtc-egress", PermissionOrigin: base, AllowWebRTC: true}); err != nil {
		t.Fatal(err)
	}
	close(granted)
	readPhase("granted")
	checkProtected("granted")
	wait("pending HTTPS stream", func() bool { return len(streamOpened) > 0 && !b.active.loading })
	before := proxied.Load()
	if before == 0 {
		t.Fatal("test page did not use the proxy")
	}
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-status", Status: "stopped"}); err != nil {
		t.Fatal(err)
	}
	// The document cannot send its offline results over the closed route. Wait for
	// an in-page title change before reconnecting, then collect the buffered report.
	wait("offline ICE complete", func() bool { return b.active.title == "offline-complete" })
	checkProtected("offline")
	if proxied.Load() != before {
		t.Fatal("offline browser opened a new proxy connection")
	}
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-status", Status: "connected"}); err != nil {
		t.Fatal(err)
	}
	if !readPhase("offline").OfflineBlocked {
		t.Fatal("the disconnected page could still fetch")
	}
	readPhase("reconnected")
	checkProtected("reconnected")
	if proxied.Load() <= before {
		t.Fatal("the page did not reconnect via the proxy")
	}
	// localDomains maps the STUN name to localhost inside Gecko. Check both
	// names before the explicit localhost logging control can contaminate it.
	gatheringLog := readWebRTCDNSLog(t, logPath)
	for _, name := range []string{host, stunHost, "localhost"} {
		if webRTCLocalResolution(gatheringLog, name) {
			t.Fatalf("proxy-only ICE gathering resolved %s locally", name)
		}
	}
	if err := b.openTab("Resolver observation control", localURL+"/resolver-control", PageOptions{KeepLogin: true}, false); err != nil {
		t.Fatal(err)
	}
	if err := pumpUntil(func() bool {
		if err := b.poll(); err != nil {
			t.Fatal(err)
		}
		return resolverControl.Load() > 0
	}, 15*time.Second); err != nil {
		t.Fatal("native resolver observation control did not load", err)
	}
	b.releaseProfiles()
	protectedLog := readWebRTCDNSLog(t, logPath)
	if !webRTCLocalResolution(protectedLog, "localhost") {
		t.Fatal("native resolver logger did not observe the localhost control")
	}
	if webRTCLocalResolution(protectedLog, stunHost) || webRTCLocalResolution(protectedLog, host) {
		t.Fatal("protected page or STUN target was resolved locally")
	}
	checkProtected("browser closed")
	t.Logf("protected DNS observation passed, proxy connections=%d", proxied.Load())

	// Change only disposable automation preferences for the observation control.
	// Loopback ICE and localDomains are also present in the protected profile.
	controlProfile := filepath.Join(root, "automation-control")
	controlLog := filepath.Join(root, "control-dns.log")
	writeWebRTCEgressProfile(t, controlProfile, controlLog, stunHost, host, origin)
	for _, name := range []string{"APPDATA", "LOCALAPPDATA", "HOME", "USERPROFILE", "TEMP", "TMP"} {
		path := filepath.Join(controlProfile, "environment", name)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(name, path)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	control, err := mullvad.StartAutomation(ctx, mullvad.Options{Standalone: true, Executable: b.engine.mullvadExecutable, ProfileDir: controlProfile, ProxyAddr: proxy.Addr(), KeepLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	defer control.Close()
	var controlPrefs map[string]bool
	if err := control.Chrome(ctx, `
for (const name of ['media.peerconnection.enabled', 'media.peerconnection.ice.proxy_only'])
  Services.prefs.unlockPref(name);
Services.prefs.setBoolPref('media.peerconnection.enabled', true);
Services.prefs.setBoolPref('media.peerconnection.ice.proxy_only', false);
return Object.fromEntries([
  'media.peerconnection.enabled', 'media.peerconnection.use_document_iceservers',
  'media.peerconnection.ice.proxy_only', 'media.peerconnection.ice.proxy_only_if_behind_proxy',
  'media.peerconnection.ice.relay_only', 'media.peerconnection.ice.no_host', 'media.peerconnection.ice.loopback'
].map(name => [name, Services.prefs.getBoolPref(name, false)]));
`, nil, &controlPrefs); err != nil {
		t.Fatal(err)
	}
	if !controlPrefs["media.peerconnection.enabled"] || controlPrefs["media.peerconnection.ice.proxy_only"] {
		t.Fatal("direct ICE control preferences were not applied")
	}
	if err := control.Navigate(ctx, control.ActiveContext(), base+"/control", false); err != nil {
		t.Fatal(err)
	}
	observed := readPhase("control")
	for i, probe := range probes {
		result := observed.Results[i]
		t.Logf("direct ICE control target %d (%s): binding requests=%d, reflexive=%t", i, probe.family, probe.requests.Load(), result.Reflexive)
		if probe.requests.Load() == 0 || !result.Reflexive {
			t.Errorf("direct ICE control did not validate %s target %d", probe.family, i)
		}
	}
	if !observed.Results[len(probes)].Reflexive {
		t.Log("hostname STUN target did not produce a reflexive candidate; hostname coverage uses separate DNS observation")
	}
	if err := control.Chrome(ctx, `
const dns = Cc['@mozilla.org/network/dns-service;1'].getService(Ci.nsIDNSService);
return new Promise((resolve, reject) => {
  const listener = {
    onLookupComplete(request, record, status) {
      if (status) reject(new Error('DNS observation control failed ' + status));
      else resolve(true);
    },
    QueryInterface: ChromeUtils.generateQI(['nsIDNSListener'])
  };
  dns.asyncResolve(arguments[0], 0, 0, null, listener, Services.tm.currentThread);
});
`, []any{stunHost}, nil); err != nil {
		t.Fatal(err)
	}
	control.Close()
	if !webRTCLocalResolution(readWebRTCDNSLog(t, controlLog), stunHost) {
		t.Fatal("native DNS observation control did not record the controlled hostname")
	}
	t.Log("separate native DNS control passed")
}

// Return counts instead of addresses, candidates or the host's SDP. The test
// closes every peer before it reports and never exchanges SDP with a remote peer.
const webRTCEgressPage = `<!doctype html><title>WebRTC egress fixture</title><script>
const servers = %s;
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
async function observe(server) {
  const result = { candidates: 0 };
  let pc;
  try {
    pc = new RTCPeerConnection({iceServers: [{urls: server}]});
    result.configured = JSON.stringify(pc.getConfiguration().iceServers).includes(server);
    pc.onicecandidate = event => {
      if (!event.candidate) return;
      result.candidates++;
      if (event.candidate.candidate.includes(' typ srflx')) result.reflexive = true;
    };
    pc.createDataChannel('controlled-egress');
    await pc.setLocalDescription(await pc.createOffer());
    result.offer = pc.localDescription?.type === 'offer' && pc.localDescription.sdp.includes('a=ice-ufrag:');
    await delay(6000);
  } catch (error) { result.error = error.name; }
  finally { pc?.close(); }
  return result;
}
async function report(phase, offlineBlocked) {
  const results = await Promise.all(servers.map(observe));
  const body = JSON.stringify({phase, results, offlineBlocked});
  if (phase === 'offline') document.title = 'offline-complete';
  for (;;) {
    try { await fetch('/report', {method:'POST', body}); return; }
    catch (error) {
      if (phase !== 'offline') throw error;
      await delay(250);
    }
  }
}
(async () => {
  if (location.pathname === '/control') return report('control');
  await report('default');
  await report('granted');
  try { await fetch('/await-disconnect'); return; } catch {}
  const blocked = await fetch('/offline').then(() => false, () => true);
  await report('offline', blocked);
  await report('reconnected');
})();</script>`

func writeWebRTCEgressProfile(t *testing.T, profile, logPath, stunHost, host string, origin *httptest.Server) {
	t.Helper()
	if err := os.MkdirAll(profile, 0700); err != nil {
		t.Fatal(err)
	}
	prefs := map[string]any{
		"logging.config.LOG_FILE":                             logPath,
		"logging.config.sync":                                 true,
		"logging.config.clear_on_startup":                     false,
		"logging.nsHostResolver":                              5,
		"network.dns.localDomains":                            stunHost,
		"media.peerconnection.ice.loopback":                   true,
		"media.peerconnection.ice.no_host":                    false,
		"media.peerconnection.ice.default_address_only":       false,
		"media.peerconnection.ice.relay_only":                 false,
		"media.peerconnection.ice.proxy_only_if_behind_proxy": false,
		"media.peerconnection.use_document_iceservers":        true,
	}
	var text strings.Builder
	for name, value := range prefs {
		key, _ := json.Marshal(name)
		encoded, _ := json.Marshal(value)
		fmt.Fprintf(&text, "user_pref(%s, %s);\n", key, encoded)
	}
	if err := os.WriteFile(filepath.Join(profile, "prefs.js"), []byte(text.String()), 0600); err != nil {
		t.Fatal(err)
	}
	fingerprint := fmt.Sprintf("% X", sha256.Sum256(origin.Certificate().Raw))
	entry := host + ":443:\tOID.2.16.840.1.101.3.4.2.1\t" + strings.ReplaceAll(fingerprint, " ", ":") + "\t\n"
	if err := os.WriteFile(filepath.Join(profile, "cert_override.txt"), []byte(entry), 0600); err != nil {
		t.Fatal(err)
	}
}

func readWebRTCDNSLog(t *testing.T, logPath string) string {
	t.Helper()
	files, err := filepath.Glob(logPath + "*")
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		text.Write(raw)
	}
	return text.String()
}

// The origin attributes of a proxy-IP lookup can contain the website hostname.
// Match the actual lookup target to avoid counting its origin attributes.
func webRTCLocalResolution(log, host string) bool {
	return strings.Contains(log, "Resolving host ["+host+"]") || strings.Contains(log, "DNSService::AsyncResolve "+host)
}
