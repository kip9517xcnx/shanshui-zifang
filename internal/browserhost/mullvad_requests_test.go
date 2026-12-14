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
	"sync/atomic"
	"testing"
	"time"
)

// Large preloaded modules exercise concurrent request approval. Loopback ports keep the
// denied origin reachable directly, so the tab's policy has to reject the requests itself.
func TestMullvadConcurrentModuleRequests(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad runtime not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var hits atomic.Int32
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); w.WriteHeader(http.StatusNoContent) }))
	defer denied.Close()
	padding := strings.Repeat("/* module payload for parallel downloads */\n", 4096)
	result := make(chan string, 1)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		switch r.URL.Path {
		case "/ready":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Ready to open form</title>`)
		case "/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, `<!doctype html><title>Module test</title><link rel="modulepreload" href="/a.js"><link rel="modulepreload" href="/b.js"><link rel="modulepreload" href="/c.js"><link rel="stylesheet" href="/style.css"><script type="module" src="/main.js"></script><main></main>`)
		case "/style.css":
			w.Header().Set("Content-Type", "text/css")
			fmt.Fprint(w, padding, "main{display:block}")
		case "/a.js", "/b.js", "/c.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, padding, "export default 1;")
		case "/main.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprint(w, padding, `import a from './a.js';import b from './b.js';import c from './c.js';if(a+b+c===3)(await import('./form.js')).mount();`)
		case "/form.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprintf(w, `export async function mount(){
                document.querySelector('main').innerHTML='<form><input type="password"></form>';
                const rejected=url=>fetch(url,{mode:'no-cors'}).then(()=>false,()=>true);
                const worker=new Worker('/worker.js');
                const results=await Promise.all([rejected(%q),rejected('/redirect'),new Promise(resolve=>{worker.onmessage=e=>resolve(e.data);worker.onerror=()=>resolve(false)})]);
                worker.terminate();await fetch('/result',{method:'POST',body:JSON.stringify(results)});
            }`, denied.URL+"/direct")
		case "/worker.js":
			w.Header().Set("Content-Type", "application/javascript")
			fmt.Fprintf(w, `fetch(%q,{mode:'no-cors'}).then(()=>postMessage(false),()=>postMessage(true));`, denied.URL+"/worker")
		case "/redirect":
			http.Redirect(w, r, denied.URL+"/next", http.StatusFound)
		case "/result":
			body, _ := io.ReadAll(io.LimitReader(r.Body, 80))
			select {
			case result <- string(body):
			default:
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", "")
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "1")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
	w, err := host.OpenTunnelTab("module-test", "Module test", "site", origin.URL+"/ready", "local", PageOptions{KeepLogin: true, LocalOrigins: []string{origin.URL}})
	if err != nil {
		t.Fatal(err)
	}
	host.processPendingPresets()
	page := w.activeTab().page
	if err := pumpUntil(func() bool {
		host.processMullvadEvents()
		return w.chromeTitle() == "Ready to open form" && page.remote != nil && !page.remote.state.Loading
	}, 20*time.Second); err != nil {
		t.Fatal("neutral document did not finish loading")
	}
	if err := page.Navigate(origin.URL + "/"); err != nil {
		t.Fatal(err)
	}
	var reply string
	err = pumpUntil(func() bool {
		host.processMullvadEvents()
		select {
		case reply = <-result:
			return true
		default:
			return hits.Load() != 0
		}
	}, 30*time.Second)
	if err != nil || reply != "[true,true,true]" || hits.Load() != 0 || host.BlockedCount() < 3 {
		var document string
		if page.remote != nil {
			cc, stop := context.WithTimeout(ctx, 2*time.Second)
			data, _ := page.remote.session.Execute(cc, page.remote.context, `({path:location.pathname,ready:document.readyState,form:!!document.querySelector('input[type=password]'),resources:performance.getEntriesByType('resource').map(e=>new URL(e.name).pathname)})`)
			stop()
			document = string(data)
		}
		t.Logf("local document %s", document)
		t.Fatalf("form results=%q, unexpected requests=%d, blocked=%d, wait=%v", reply, hits.Load(), host.BlockedCount(), err)
	}
}
