//go:build windows

package browserhost

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

type webRTCEgressReport struct {
	Server, State, Error, Config string
	Offer                        bool
	Candidates                   []string
}

// Exercise ICE gathering in the shipped standalone Gecko path after granting
// WebRTC. STUN targets use this machine only, with no public STUN service.
// Native resolver logs cover resolution attempts, including cached/local names.
// A disposable automation control permits direct ICE and probes native DNS so
// a dead UDP fixture or disabled logger cannot make the privacy check pass.
func TestStandaloneGeckoWebRTCProxyOnlyEgress(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")

	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var probeIP net.IP
	for _, address := range addresses {
		if ip, ok := address.(*net.IPNet); ok && ip.IP.To4() != nil && !ip.IP.IsLoopback() && !ip.IP.IsUnspecified() {
			probeIP = ip.IP.To4()
			break
		}
	}
	if probeIP == nil {
		t.Skip("requires a non-loopback IPv4 address for the controlled STUN observation")
	}
	stun, err := net.ListenUDP("udp4", &net.UDPAddr{IP: probeIP})
	if err != nil {
		t.Fatal(err)
	}
	var packets atomic.Int64
	stunStopped := make(chan struct{})
	go func() {
		defer close(stunStopped)
		buf := make([]byte, 2048)
		for {
			n, peer, err := stun.ReadFromUDP(buf)
			if err != nil {
				return
			}
			packets.Add(1)
			if n < 20 || binary.BigEndian.Uint16(buf[:2]) != 1 || binary.BigEndian.Uint32(buf[4:8]) != 0x2112a442 {
				continue
			}
			response := make([]byte, 32)
			copy(response, buf[:20])
			binary.BigEndian.PutUint16(response[:2], 0x0101)
			binary.BigEndian.PutUint16(response[2:4], 12)
			binary.BigEndian.PutUint16(response[20:22], 0x0020)
			binary.BigEndian.PutUint16(response[22:24], 8)
			response[25] = 1
			binary.BigEndian.PutUint16(response[26:28], uint16(peer.Port)^0x2112)
			binary.BigEndian.PutUint32(response[28:32], binary.BigEndian.Uint32(peer.IP.To4())^0x2112a442)
			_, _ = stun.WriteToUDP(response, peer)
		}
	}()
	defer func() { _ = stun.Close(); <-stunStopped }()

	const host = "rtc-egress-fixture.test"
	const stunHost = "rtc-stun-fixture.test"
	port := stun.LocalAddr().(*net.UDPAddr).Port
	servers := []string{fmt.Sprintf("stun:%s:%d", probeIP.String(), port), fmt.Sprintf("stun:%s:%d", stunHost, port)}
	reports := make(chan webRTCEgressReport, 8)
	var resolverControl atomic.Int64
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/resolver-control" {
			resolverControl.Add(1)
			io.WriteString(w, "<!doctype html><title>Resolver observation control</title>")
			return
		}
		if r.URL.Path == "/report" {
			var report webRTCEgressReport
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&report); err != nil {
				http.Error(w, "invalid ICE report", http.StatusBadRequest)
				return
			}
			select {
			case reports <- report:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		encoded, _ := json.Marshal(servers)
		fmt.Fprintf(w, `<!doctype html><title>WebRTC egress fixture</title><script>
(async () => {
  for (const server of %s) {
    const report = {server, offer: false, state: '', candidates: [], error: ''};
    let pc;
    try {
      pc = new RTCPeerConnection({iceServers: [{urls: server}]});
      report.config = JSON.stringify(pc.getConfiguration());
      pc.onicecandidate = event => { if (event.candidate) report.candidates.push(event.candidate.candidate); };
      pc.createDataChannel('controlled-egress');
      await pc.setLocalDescription(await pc.createOffer());
      report.offer = pc.localDescription?.type === 'offer' && pc.localDescription.sdp.includes('a=ice-ufrag:');
      // A proxy-only session without TURN can remain in the initial ICE state.
      // Observe the full interval in either state before closing the peer.
      await new Promise(resolve => setTimeout(resolve, 6000));
      report.state = pc.iceGatheringState;
    } catch (error) { report.error = error.name + ': ' + error.message; }
    finally { pc?.close(); }
    await fetch('/report', {method: 'POST', body: JSON.stringify(report)});
  }
})();</script>`, encoded)
	}))
	defer origin.Close()
	var proxied atomic.Int64
	proxy, err := browserproxy.StartWithOptions(chain.DialerFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != host+":443" {
			return nil, fmt.Errorf("unknown controlled destination %q", address)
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
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", Status: "connected", AllowExternal: true, AllowHosts: []string{host}, LocalOrigins: []string{localURL}}); err != nil {
		t.Fatal(err)
	}
	base := "https://" + host
	if err := b.openTab("WebRTC proxy egress", base+"/protected", PageOptions{KeepLogin: true, SiteID: "rtc-egress", PermissionOrigin: base, AllowWebRTC: true}, false); err != nil {
		t.Fatal(err)
	}
	var protected []webRTCEgressReport
	if err := pumpUntil(func() bool {
		if err := b.poll(); err != nil {
			t.Fatal(err)
		}
		select {
		case report := <-reports:
			protected = append(protected, report)
		default:
		}
		return len(protected) == len(servers)
	}, 35*time.Second); err != nil {
		t.Fatalf("protected ICE reports %v: %v", protected, err)
	}
	for i, report := range protected {
		if report.Server != servers[i] || !report.Offer || (report.State != "new" && report.State != "complete" && report.State != "gathering") || report.Error != "" || !strings.Contains(report.Config, servers[i]) || len(report.Candidates) != 0 {
			t.Fatalf("proxy-only ICE gathering: %+v", report)
		}
	}
	if proxied.Load() == 0 || packets.Load() != 0 {
		t.Fatalf("protected proxy dials=%d direct STUN packets=%d", proxied.Load(), packets.Load())
	}
	// localDomains maps the STUN name to localhost inside Gecko. Check both
	// names before the explicit localhost logging control can contaminate it.
	gatheringLog := readWebRTCDNSLog(t, logPath)
	for _, name := range []string{host, stunHost, "localhost"} {
		if webRTCLocalResolution(gatheringLog, name) {
			t.Fatalf("proxy-only ICE gathering resolved %s locally:\n%s", name, gatheringLog)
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
		t.Fatalf("native resolver logger did not observe the localhost control: %s", protectedLog)
	}
	if webRTCLocalResolution(protectedLog, stunHost) || webRTCLocalResolution(protectedLog, host) || packets.Load() != 0 {
		t.Fatalf("proxy-only gathering used local resolution or UDP: STUN=%d\n%s", packets.Load(), protectedLog)
	}
	var resolverTargets []string
	for _, line := range strings.Split(protectedLog, "\n") {
		if _, target, ok := strings.Cut(line, "Resolving host ["); ok {
			target, _, _ = strings.Cut(target, "]")
			if !slices.Contains(resolverTargets, target) {
				resolverTargets = append(resolverTargets, target)
			}
		}
	}
	slices.Sort(resolverTargets)
	t.Logf("protected native resolver targets: %v", resolverTargets)
	t.Logf("standalone WebRTC granted: %d ICE offers observed for six seconds each, no candidates, zero direct STUN packets, no local resolution of page/STUN hosts; proxy dials=%d", len(protected), proxied.Load())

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
	t.Logf("direct ICE control preferences: %v", controlPrefs)
	if err := control.Navigate(ctx, control.ActiveContext(), base+"/control", false); err != nil {
		t.Fatal(err)
	}
	var observed []webRTCEgressReport
	if err := pumpUntil(func() bool {
		select {
		case report := <-reports:
			observed = append(observed, report)
		default:
		}
		return len(observed) == len(servers) && packets.Load() > 0
	}, 35*time.Second); err != nil {
		t.Fatalf("direct ICE observation control failed: reports=%+v STUN packets=%d\n%s", observed, packets.Load(), readWebRTCDNSLog(t, controlLog))
	}
	for i, report := range observed {
		if report.Server != servers[i] || !report.Offer || report.Error != "" || !strings.Contains(report.Config, servers[i]) || len(report.Candidates) == 0 {
			t.Fatalf("direct ICE observation control: %+v", report)
		}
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
	if !slices.ContainsFunc(observed[0].Candidates, func(candidate string) bool { return strings.Contains(candidate, " typ srflx") }) {
		t.Fatalf("controlled STUN response did not produce a server-reflexive candidate: %+v", observed[0])
	}
	control.Close()
	if !webRTCLocalResolution(readWebRTCDNSLog(t, controlLog), stunHost) {
		t.Fatal("native DNS observation control did not record the controlled hostname")
	}
	t.Logf("disposable direct-ICE control observed STUN packets=%d; separate native DNS control recorded %s", packets.Load(), stunHost)
}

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
