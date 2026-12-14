//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

// Measuring in the first inline script and in a newly created worker catches
// Gecko reverting to UTC when it creates a new realm under full RFP.
func TestInteractiveMullvadTimeZone(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad component not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const readZone = `function readZone(){return [Intl.DateTimeFormat().resolvedOptions().timeZone,new Date('2026-01-15T12:00:00Z').getTimezoneOffset(),new Date('2026-07-15T12:00:00Z').getTimezoneOffset()].join(',')}`
	reports := make(chan string, 12)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Logf("local fixture %s %s", r.Method, r.URL.Path)
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/report":
			b, _ := io.ReadAll(io.LimitReader(r.Body, 1024))
			reports <- string(b)
			w.WriteHeader(http.StatusNoContent)
		case "/frame":
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<script>`+readZone+`;parent.postMessage(readZone(),location.origin)</script>`)
		case "/favicon.ico":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, `<!doctype html><title>Timezone test</title><script>`+readZone+`;
const first=readZone(),script=URL.createObjectURL(new Blob([readZone.toString()+';postMessage(readZone())'],{type:'text/javascript'}));
const worker=new Worker(script);const result=new Promise(resolve=>{worker.onmessage=e=>resolve(e.data);worker.onerror=e=>resolve('worker-error')});
const frame=new Promise(resolve=>addEventListener('message',e=>{if(e.source===frames[0])resolve(e.data)}));
Promise.all([result,frame]).then(([bg,child])=>{worker.terminate();URL.revokeObjectURL(script);fetch('/report',{method:'POST',body:[location.pathname,first,bg,child].join('|')})});</script><iframe src="/frame"></iframe>`)
		}
	}))
	defer site.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 170*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	host, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err := host.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	opts := PageOptions{TimeZone: "Asia/Shanghai", KeepLogin: true, LocalOrigins: []string{site.URL}}
	open := func(path string) *TunnelWindow {
		t.Helper()
		w, err := host.OpenTunnelTab("tz", "time zone", path, site.URL+path, "local", opts)
		if err != nil {
			t.Fatal(err)
		}
		host.processPendingPresets()
		return w
	}
	check := func(path, zone string) {
		t.Helper()
		var got string
		err := pumpUntil(func() bool {
			host.processMullvadEvents()
			select {
			case got = <-reports:
				return true
			default:
				return false
			}
		}, 20*time.Second)
		want := path + strings.Repeat("|"+zone, 3)
		if err != nil || got != want {
			p := host.tunnelWindows["tz"].activeTab().page
			target, reason := host.LastBlocked()
			t.Logf("last denied fixture request = %s %s", target, reason)
			t.Fatalf("%s: got %q, expected %q (%v), remote=%t failure=%+v", path, got, want, err, p.remote != nil, p.failure)
		}
	}
	w, err := host.OpenTunnelWithOptions("tz", "time zone", "connecting", opts)
	if err != nil {
		t.Fatal(err)
	}
	w.prepareMullvadStartup("preset", true)
	launched := time.Now()
	if _, err := w.mullvadStartup.wait(w); err != nil {
		t.Fatalf("timezone test kernel startup after %v: %v", time.Since(launched), err)
	}
	host.UpdateTunnelStatus(w.id, "local")
	w = open("/first")
	check("/first", "Asia/Shanghai,-480,-480")
	if err := w.activeTab().page.Reload(); err != nil {
		t.Fatal(err)
	}
	check("/first", "Asia/Shanghai,-480,-480")
	opts.TimeZone = "America/New_York" // An edit takes effect on the next window, including for private sites.
	opts.KeepLogin = false
	open("/second")
	check("/second", "Asia/Shanghai,-480,-480")
	host.CloseTunnel(w.id)
	opts.KeepLogin = true
	w, err = host.OpenTunnelWithOptions("tz", "time zone", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = w.restoreSessionTabs([]browserprotocol.RestoreTab{{TabSnapshot: browserprotocol.TabSnapshot{Name: "restored", URL: site.URL + "/restored", KeepLogin: true}}}); err != nil {
		t.Fatal(err)
	}
	host.processPendingPresets()
	check("/restored", "America/New_York,300,240")
	host.CloseTunnel(w.id)
	opts.TimeZone = ""
	open("/default")
	check("/default", "Atlantic/Reykjavik,0,0")
}
