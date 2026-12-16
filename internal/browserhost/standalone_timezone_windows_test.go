//go:build windows

package browserhost

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
)

// The page retains the raw graphics readbacks. Only comparisons and known
// time-zone expectations are sent back to the loopback test server.
const standaloneZoneProbe = `
function probe() {
  const result = {};
  const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  const dates = ['2026-01-15T12:00:00Z', '2026-07-15T12:00:00Z'].map(value => new Date(value));
  result.zone = ['UTC', 'Atlantic/Reykjavik', 'Etc/GMT-8', 'Asia/Shanghai', 'America/New_York', 'Australia/Sydney'].includes(zone) ? zone : 'other';
  result.offsets = dates.map(date => date.getTimezoneOffset());
  result.local = dates.every(date => {
    const expected = new Date(date.getTime() - date.getTimezoneOffset() * 60000);
    const format = new Intl.DateTimeFormat('en-GB', {hour: '2-digit', minute: '2-digit', hourCycle: 'h23'});
    const offset = date.getTimezoneOffset();
    const pad = value => String(value).padStart(2, '0');
    const tag = 'GMT' + (offset > 0 ? '-' : '+') + pad(Math.floor(Math.abs(offset) / 60)) + pad(Math.abs(offset) % 60);
    return date.getHours() === expected.getUTCHours() && format.format(date) === expected.toISOString().slice(11, 16) &&
      date.toString().includes(tag) && date.toTimeString().includes(tag);
  });
  const concurrency = navigator.hardwareConcurrency;
  result.concurrencyTier = concurrency <= 2 ? 'at-most-2' : concurrency <= 4 ? '3-or-4' : concurrency <= 8 ? '5-to-8' : 'over-8';
  const canvas = () => typeof document === 'object' ? document.createElement('canvas') : new OffscreenCanvas(300, 150);
  try {
    const c = canvas();
    const context = c.getContext('2d');
    context.fillStyle = '#f60';
    context.fillRect(12, 1, 182, 37);
    context.fillStyle = '#069';
    context.fillText('Shanshui test', 4, 18);
    const read = () => context.getImageData(0, 0, 300, 150).data;
    const first = read(), second = read();
    result.pixels = first.some((pixel, i) => pixel !== second[i]) ? 'varied' : 'stable';
    if (c.toDataURL) result.dataURL = c.toDataURL() !== c.toDataURL() ? 'varied' : 'stable';
  } catch (error) { result.pixels = error.name; }
  try {
    const gl = canvas().getContext('webgl');
    const ext = gl?.getExtension('WEBGL_debug_renderer_info');
    result.webgl = !gl ? 'disabled' : !ext ? 'masked' : gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) === 'Mozilla' ? 'generic' : 'other';
  } catch (error) { result.webgl = error.name; }
  return result;
}
`

const standaloneZonePage = `
const first = probe();
function receive(port) {
  return new Promise((resolve, reject) => {
    port.onmessage = event => resolve(event.data);
    port.onerror = () => reject(new Error('worker'));
  });
}
function frame(url) {
  const child = document.createElement('iframe');
  return new Promise(resolve => {
    addEventListener('message', event => {
      if (event.source === child.contentWindow && event.origin === new URL(url, location.href).origin) resolve(event.data);
    });
    child.src = url;
    document.body.appendChild(child);
  });
}
async function dedicated() {
  const worker = new Worker('/worker.js');
  try { return await receive(worker); } finally { worker.terminate(); }
}
async function shared(inline) {
  if (typeof SharedWorker === 'undefined') return {unavailable: 'disabled'};
  const source = probe.toString() + ';self.onconnect = event => event.ports[0].postMessage(probe());';
  const path = inline ? URL.createObjectURL(new Blob([source], {type: 'text/javascript'})) : '/shared.js';
  let worker;
  try {
    worker = new SharedWorker(path);
    const failure = new Promise(resolve => { worker.onerror = event => resolve({unavailable: 'worker-error'}); });
    return await Promise.race([failure, receive(worker.port)]);
  } finally { worker?.port.close(); if (inline) URL.revokeObjectURL(path); }
}
async function service() {
  if (!navigator.serviceWorker) return {unavailable: 'disabled'};
  const registration = await navigator.serviceWorker.register('/service.js');
  try {
    const active = (await navigator.serviceWorker.ready).active;
    const channel = new MessageChannel();
    const reply = receive(channel.port1);
    active.postMessage('probe', [channel.port2]);
    return await reply;
  } finally { await registration.unregister(); }
}
async function inspect() {
  const reports = {page: first};
  const probes = {frame: () => frame('/frame'), cross: () => frame(otherOrigin + '/frame'), dedicated, shared: () => shared(false), inline: () => shared(true), service};
  for (const [name, run] of Object.entries(probes)) {
    try {
      const timeout = new Promise(resolve => setTimeout(() => resolve({unavailable: 'timeout'}), 8000));
      reports[name] = await Promise.race([run(), timeout]);
    } catch (error) { reports[name] = {unavailable: error.name}; }
  }
  await fetch('/report', {method:'POST', body:JSON.stringify(reports)});
}
addEventListener('DOMContentLoaded', inspect);
`

type standaloneZoneReport struct {
	Zone, Pixels, DataURL, WebGL, Unavailable string
	Offsets                                   []int
	Local                                     bool
	ConcurrencyTier                           string
}

func TestStandaloneGeckoTimeZoneSurfaces(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "1")
	frame := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><script>"+standaloneZoneProbe+"parent.postMessage(probe(), '*')</script>")
	}
	other := httptest.NewServer(http.HandlerFunc(frame))
	defer other.Close()
	reports := make(chan map[string]standaloneZoneReport, 8)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/javascript")
		switch r.URL.Path {
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprintf(w, "<!doctype html><title>Time zone</title><script>const otherOrigin = %q;\n%s\n%s</script><body></body>", other.URL, standaloneZoneProbe, standaloneZonePage)
		case "/frame":
			frame(w, r)
		case "/worker.js":
			io.WriteString(w, standaloneZoneProbe+"postMessage(probe());")
		case "/shared.js":
			t.Log("shared worker resource requested")
			io.WriteString(w, standaloneZoneProbe+"self.onconnect = event => event.ports[0].postMessage(probe());")
		case "/service.js":
			io.WriteString(w, standaloneZoneProbe+"onmessage = event => event.ports[0].postMessage(probe());")
		case "/report":
			var report map[string]standaloneZoneReport
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&report); err != nil {
				http.Error(w, "invalid report", http.StatusBadRequest)
				return
			}
			select {
			case reports <- report:
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "timezone-test", ctx: t.Context(), profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	var baselineConcurrencyTier string
	for _, sample := range []struct {
		zone     string
		jan, jul int
	}{
		{"", 0, 0}, {"America/New_York", 300, 240}, {"Australia/Sydney", -660, -600}, {"Asia/Shanghai", -480, -480},
	} {
		blockedBefore := b.engine.BlockedCount()
		_, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", Status: "local", TimeZone: sample.zone, LocalOrigins: []string{fixture.URL, other.URL}})
		if err != nil {
			t.Fatal(err)
		}
		if err := b.openTab("Time zone", fixture.URL+"/", PageOptions{KeepLogin: true}, false); err != nil {
			t.Fatal(err)
		}
		var got map[string]standaloneZoneReport
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			select {
			case got = <-reports:
				return true
			default:
				return false
			}
		}, 24*time.Second); err != nil {
			t.Fatal(err)
		}
		if sample.zone == "" {
			baselineConcurrencyTier = got["page"].ConcurrencyTier
		}
		blockedAfter := b.engine.BlockedCount()
		if blockedAfter > blockedBefore {
			t.Logf("blocked requests=%d", blockedAfter-blockedBefore)
		}
		for _, realm := range []string{"page", "frame", "cross", "dedicated", "shared", "inline", "service"} {
			report := got[realm]
			t.Logf("zone=%q realm=%s zoneMatch=%t local=%t pixels=%s dataURL=%s webgl=%s unavailable=%q", sample.zone, realm, report.Zone == got["page"].Zone, report.Local, report.Pixels, report.DataURL, report.WebGL, report.Unavailable)
			if realm == "service" && report.Unavailable == "disabled" {
				t.Logf("service worker unavailable in this pinned runtime")
				continue
			}
			if (realm == "shared" || realm == "inline") && (report.Unavailable == "disabled" || report.Unavailable == "worker-error") {
				t.Logf("%s worker unavailable, no measurements", realm)
				continue
			}
			if report.Unavailable != "" || !report.Local || len(report.Offsets) != 2 || report.Offsets[0] != sample.jan || report.Offsets[1] != sample.jul || (sample.zone != "" && report.Zone != sample.zone) {
				t.Errorf("%s timezone mismatch for %q", realm, sample.zone)
			}
			if report.Zone != got["page"].Zone || (sample.zone == "" && report.Zone != "UTC" && report.Zone != "Atlantic/Reykjavik") {
				t.Errorf("unexpected time zone identifier in %s for %q", realm, sample.zone)
			}
			if baselineConcurrencyTier == "" || report.ConcurrencyTier != baselineConcurrencyTier {
				t.Errorf("%s hardware concurrency differs from the default page", realm)
			}
			window := realm == "page" || realm == "frame" || realm == "cross"
			if report.Pixels != "varied" || (window && report.DataURL != "varied") {
				t.Errorf("%s repeated canvas readbacks lost variation for %q", realm, sample.zone)
			}
			switch report.WebGL {
			case "disabled", "generic", "masked":
			default:
				t.Errorf("unexpected %s WebGL renderer category for %q", realm, sample.zone)
			}
		}
		b.releaseProfiles()
	}
}
