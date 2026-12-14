//go:build windows

package browserhost

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/torruntime"
)

func TestHiddenRealMullvadTorOnion(t *testing.T) {
	if os.Getenv("SHANSHUI_TEST_TOR_DIR") == "" || os.Getenv("SHANSHUI_TEST_TOR_STATE") == "" || os.Getenv("SHANSHUI_TEST_NETWORK_SOCKS") == "" || os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("real Tor, upstream proxy and Mullvad fixtures not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	useAutomationHarness(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	dir := os.Getenv("SHANSHUI_TEST_TOR_DIR")
	base := os.Getenv("SHANSHUI_TEST_TOR_STATE")
	socks := os.Getenv("SHANSHUI_TEST_NETWORK_SOCKS")
	state, err := os.MkdirTemp(base, "hidden-browser-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(state)
	ctx, cancel := context.WithTimeout(context.Background(), 160*time.Second)
	defer cancel()
	upstream := &chain.SOCKS5{Base: chain.Direct{}, ProxyAddr: socks, HandshakeTimeout: 25 * time.Second}
	tor, err := torruntime.Start(ctx, dir, filepath.Join(state, "tor"), "browser-test", upstream, true, func(p int, detail string) { t.Logf("Tor bootstrap %d%% %s", p, detail) })
	if err != nil {
		t.Fatal(err)
	}
	defer tor.Close()
	proxy, err := browserproxy.StartWithOptions(tor, false)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	const host = "2gzyxa5ihm7nsggfxnu52rck2vv4rvmdlkiu3zzui5du4xyclen53wid.onion"
	proxy.SetHosts([]string{host})
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", proxy.Addr())
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")
	data := filepath.Join(state, "webview")
	if err = os.MkdirAll(data, 0700); err != nil {
		t.Fatal(err)
	}
	h, err := startHost(ctx, data, browserHostArgs(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.enableMullvad("shanshui.exe", state); err != nil {
		t.Fatal(err)
	}
	target := "http://" + host + "/index.html"
	opts := PageOptions{KeepLogin: true, AllowExternal: true, AllowHosts: []string{host}}
	window, err := h.OpenTunnelTab("hidden-tor", "hidden", "Tor", target, "connected", opts)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(70 * time.Second)
	var last string
	var loggedTitle bool
	var lastErr error
	for time.Now().Before(deadline) {
		h.processPendingPresets()
		h.processMullvadEvents()
		h.processPendingRetries()
		tab := window.activeTab()
		if tab != nil && tab.page != nil && tab.page.remote != nil {
			if tab.page.failure != nil {
				t.Fatalf("onion page failed after %v: %+v, navigation: %+v, state: %+v", 70*time.Second-time.Until(deadline), tab.page.failure, tab.page.remote.navigation, tab.page.remote.state)
			}
			last, lastErr = tab.page.executeScript("JSON.stringify({url:location.href,title:document.title,ready:document.readyState})")
			if lastErr == nil && !loggedTitle && strings.Contains(strings.ToLower(last), "tor project") {
				t.Logf("onion page started: %s, pending=%v deadline=%v", last, tab.page.isOpeningPreset(), tab.page.presetDeadline)
				loggedTitle = true
			}
			if lastErr == nil && strings.Contains(last, host) && strings.Contains(strings.ToLower(last), "tor project") && strings.Contains(last, "complete") {
				t.Logf("real embedded Mullvad loaded onion page: %s", last)
				return
			}
		}
		pumpOnce()
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("Mullvad onion load did not complete: result=%s error=%v", last, lastErr)
}
