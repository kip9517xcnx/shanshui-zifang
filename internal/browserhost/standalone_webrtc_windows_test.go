//go:build windows

package browserhost

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// The same two documents stay open throughout. No capture device, remote
// peer, STUN server, or exchange of SDP/candidates is involved.
func TestStandaloneGeckoLiveWebRTCPolicy(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	type report struct{ source, phase, result string }
	reports := make(chan report, 48)
	var phase, serial atomic.Int64
	makeServer := func(name, frame string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			switch r.URL.Path {
			case "/phase":
				fmt.Fprint(w, phase.Load())
			case "/report":
				q := r.URL.Query()
				reports <- report{name + q.Get("id"), q.Get("phase"), q.Get("result")}
				w.WriteHeader(http.StatusNoContent)
			case "/":
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprintf(w, `<!doctype html><title>RTC fixture</title><script>
const id = %d, RTC = window.RTCPeerConnection;
let previous = '', pc;
async function check() {
  try {
    const phase = await (await fetch('/phase')).text();
    if (phase !== previous) {
      previous = phase;
      let result = 'allowed', candidate;
      try {
        candidate = new RTC({iceServers: []});
        candidate.createDataChannel('fixture');
        await candidate.createOffer();
        if (phase === '1') pc = candidate;
      } catch (e) { result = e.name; }
      finally { if (candidate !== pc) candidate?.close(); }
      if (phase === '2') { pc?.close(); pc = null; }
      await fetch('/report?id=' + id + '&phase=' + phase + '&result=' + encodeURIComponent(result));
    }
  } finally { setTimeout(check, 250); }
}
check();</script>`, serial.Add(1))
				if frame != "" {
					fmt.Fprintf(w, `<iframe src="%s/"></iframe>`, frame)
				}
			default:
				http.NotFound(w, r)
			}
		}))
	}
	frame := makeServer("frame", "")
	defer frame.Close()
	page := makeServer("page", frame.URL)
	defer page.Close()
	b := standaloneBrowser{id: "rtc-test", ctx: t.Context(), profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", Status: "local", LocalOrigins: []string{page.URL, frame.URL}}); err != nil {
		t.Fatal(err)
	}
	if err := b.openTab("RTC fixture", page.URL+"/", PageOptions{KeepLogin: true, SiteID: "site", PermissionOrigin: page.URL}, false); err != nil {
		t.Fatal(err)
	}
	if err := b.duplicateTab(b.active); err != nil {
		t.Fatal(err)
	}
	expect := func(n int64, grant bool) {
		t.Helper()
		phase.Store(n)
		seen := map[string]string{}
		err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			select {
			case r := <-reports:
				if r.phase == strconv.FormatInt(n, 10) {
					seen[r.source] = r.result
				}
			default:
			}
			return len(seen) == 4
		}, 25*time.Second)
		if err != nil {
			t.Fatalf("phase %d reports %v: %v", n, seen, err)
		}
		for source, result := range seen {
			want := "NotAllowedError"
			if source[:4] == "page" && grant {
				want = "allowed"
			}
			if result != want {
				t.Fatalf("phase %d %s: got %s want %s", n, source, result, want)
			}
		}
	}
	apply := func(origin string, allow bool) controlEvent {
		t.Helper()
		reply, err := b.command(controlCommand{Identity: b.id, Cmd: "tab-permissions", SiteID: "site", PermissionOrigin: origin, AllowWebRTC: allow})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	expect(0, false)
	apply(page.URL, true)
	expect(1, true)
	if reply := apply(frame.URL, true); !reply.ActivePeers {
		t.Fatal("revocation did not report previously created peers")
	}
	expect(2, false)
	apply(page.URL, true)
	expect(3, true)
	apply("", false)
	expect(4, false)
}
