//go:build windows

package browserhost

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpasswords"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

// Covers the adapter's real entry point and the regressions that a WebView2
// test cannot catch. Set SHANSHUI_MULLVAD_DIR to the official Browser directory
// and run on an isolated Windows desktop so the native panel can receive focus.
func TestMullvadIntegration(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad runtime not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	useAutomationHarness(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3))
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	var requests, recovered, submissions atomic.Int32
	var reported atomic.Bool
	var outage atomic.Bool
	documentTail := make(chan struct{})
	finishDocument := sync.OnceFunc(func() { close(documentTail) })
	var stalledRequests atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path == "/report" && r.Method == http.MethodPost {
			reported.Store(true)
		}
		if r.URL.Path == "/stalled" && stalledRequests.Add(1) <= 2 {
			<-r.Context().Done()
			return
		}
		if r.URL.Path == "/route-retry" || r.URL.Path == "/form-retry" {
			if r.URL.Path == "/form-retry" {
				submissions.Add(1)
			}
			if outage.Load() {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					_ = conn.Close()
				}
				return
			}
			recovered.Add(1)
		}
		w.Header().Set("Content-Type", "text/html")
		if r.URL.Path == "/streamed" {
			_, _ = fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><title>Streamed page</title><body><a id="usable" href="/next">Link</a>`, strings.Repeat(" ", 8192))
			w.(http.Flusher).Flush()
			select {
			case <-documentTail:
			case <-r.Context().Done():
			}
			return
		}
		if r.URL.Path == "/login" {
			_, _ = w.Write([]byte(`<!doctype html><title>Sign in</title><form action="/signed-in" method="post">
			<input id="username" name="username" autocomplete="username" required>
			<input id="password" name="password" type="password" autocomplete="current-password" required>
			<button>Sign in</button></form>`))
			return
		}
		if r.URL.Path == "/signed-in" && r.Method == http.MethodPost {
			_, _ = w.Write([]byte(`<!doctype html><h1>Signed in</h1>`))
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><title>Native browser</title><h1>fixture</h1><script>window.report='pending';fetch('/report',{method:'POST',body:'test'}).then(r=>{window.report='fetch '+r.status});</script>`))
	}))
	defer fixture.Close()
	defer fixture.CloseClientConnections()
	defer finishDocument()
	origin := fixture.URL
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", startRoutingProxy(t, fixture.Listener.Addr().String()))
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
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
	var latestTabs []browserprotocol.TabSnapshot
	host.onTunnelState = func(state TunnelState) {
		if state.Tabs != nil {
			latestTabs = append([]browserprotocol.TabSnapshot{}, state.Tabs...)
		}
	}
	wait := func(predicate func() bool) {
		t.Helper()
		// Starting a cold profile now happens after tab selection. The kernel has
		// its own startup deadline; time this wait from the actual document request.
		host.processPendingPresets()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			host.processMullvadEvents()
			host.processPendingRetries()
			if predicate() {
				return
			}
			pumpOnce()
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("Mullvad condition timed out")
	}
	opts := PageOptions{KeepLogin: true, AllowExternal: true, LocalOrigins: []string{origin}}
	window, err := host.OpenTunnelWithOptions("mullvad-test", "Mullvad test", "connecting", opts)
	if err != nil {
		t.Fatal(err)
	}
	window.prepareMullvadStartup("site", opts.KeepLogin)
	launch := window.mullvadStartup
	if launch == nil {
		t.Fatal("Mullvad was not started while the route connected")
	}
	if _, err := launch.wait(window); err != nil {
		t.Fatalf("prepare real browser: %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("connecting window started website requests")
	}
	host.UpdateTunnelStatus("mullvad-test", "local")
	window, err = host.OpenTunnelTab("mullvad-test", "Mullvad test", "site", origin+"/first", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	page := window.activeTab().page
	if window.activeTab().home || !page.isOpeningPreset() || window.addressText() != origin+"/first" || page.remote != nil || requests.Load() != 0 {
		t.Fatal("cold preset must select its real tab and address before navigating")
	}
	wait(func() bool { return !page.isOpeningPreset() && page.remote != nil })
	if page.remote == nil || window.mullvadStartup != nil || page.remote.session != launch.session {
		t.Fatal("first tab did not use the prepared session")
	}
	var lastResult string
	var lastError error
	defer func() {
		if t.Failed() {
			t.Logf("last script=%q error=%v", lastResult, lastError)
			if page.remote != nil {
				text, _ := page.executeScript("JSON.stringify({body:document.documentElement.outerHTML,ready:document.readyState,fetch:String(fetch),report:window.report})")
				t.Logf("document %s", text)
			}
		}
	}()
	wait(func() bool {
		// A preset is visible from commit. Inspect its script after it has actually sent the request.
		if !reported.Load() || page.remote.state.Loading {
			return false
		}
		result, err := page.executeScript("window.report")
		lastResult, lastError = result, err
		return err == nil && strings.Contains(result, "fetch 200")
	})
	if _, err := host.OpenTunnelTab(window.id, window.name, "streamed", origin+"/streamed", "local", opts); err != nil {
		t.Fatal(err)
	}
	slow := window.activeTab().page
	wait(func() bool {
		if slow.remote == nil || slow.isOpeningPreset() {
			return false
		}
		value, err := slow.executeScript(`!!document.querySelector('#usable') && document.visibilityState === 'visible' && document.readyState !== 'complete'`)
		return err == nil && value == "true"
	})
	finishDocument()
	window.CloseActiveTab()
	// Expire a real stalled top-level GET without making the suite wait for the full deadline.
	stalledURL := origin + "/stalled?round=1#target"
	if _, err := host.OpenTunnelTab(window.id, window.name, "stall", stalledURL, "local", opts); err != nil {
		t.Fatal(err)
	}
	stalled := window.activeTab().page
	for attempt := int32(1); attempt <= 2; attempt++ {
		wait(func() bool {
			return stalledRequests.Load() == attempt && !stalled.presetDeadline.IsZero() && stalled.isOpeningPreset()
		})
		stalled.presetDeadline = time.Now().Add(-time.Second)
		wait(func() bool { return !stalled.isOpeningPreset() && stalled.failure != nil })
		if !stalled.failure.canRetry || stalled.failure.url != stalledURL || stalled.failure.kind != siteUnavailable {
			t.Fatalf("unexpected timeout: %+v", stalled.failure)
		}
		window.NavReload()
	}
	wait(func() bool {
		return stalledRequests.Load() == 3 && !stalled.isOpeningPreset() && !stalled.internalPage && !stalled.remote.state.Loading && stalled.Source() == stalledURL
	})
	window.CloseActiveTab()
	if window.activeTab().page != page {
		t.Fatal("retry changed the original tab")
	}
	checkMullvadViewport(t, ctx, host, window, page)
	// Exercise a trusted key on the focused Gecko window, including its native key bindings.
	// A content-only WebDriver key action bypasses this part of Firefox's input path.
	if err := page.remote.session.Chrome(ctx, `
const {event} = ChromeUtils.importESModule("chrome://remote/content/shared/webdriver/Event.sys.mjs");
event.sendSingleKey({key:"t", code:"KeyT", printable:true, ctrlKey:true, location:0}, window);
return true;`, nil, nil); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return window.activeTab().blank })
	blankIndex := window.active
	blank := window.activeTab()
	window.setAddressEditText(origin + "/address-probe")
	window.commitAddressEdit()
	if blank.page != nil || len(window.pendingAddresses) != 1 {
		t.Fatal("address submission did not return before opening the page")
	}
	window.activateTab(blankIndex - 1)
	host.processPendingAddresses()
	wait(func() bool { return blank.page != nil && blank.url == origin+"/address-probe" && !blank.state.Loading })
	if window.activeTab().page != page || blank.page.controller != nil || blank.page.remote.session != page.remote.session {
		t.Fatal("background address navigation changed selection or allocated an extra browser view")
	}
	window.closeTab(blankIndex)
	if _, err := page.executeScript("document.cookie='keep=1;max-age=3600;path=/';localStorage.setItem('marker','keep'); history.pushState({},'', '/changed?x=1#hash'); document.title='Changed title';"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		return strings.Contains(page.Source(), "/changed?x=1#hash") && window.activeTab().title == "Changed title"
	})
	if !page.remote.state.CanGoBack {
		t.Fatal("native history did not enable back")
	}
	if err := page.GoBack(); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return strings.HasSuffix(page.Source(), "/first") })
	if err := page.GoForward(); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return strings.Contains(page.Source(), "/changed?x=1#hash") })
	submitLogin := func(page *Page, username, password string) {
		t.Helper()
		if err := page.Navigate(origin + "/login"); err != nil {
			t.Fatal(err)
		}
		wait(func() bool {
			raw, err := page.executeScript(`location.pathname === '/login' && document.readyState === 'complete'`)
			return err == nil && raw == "true"
		})
		page.focusContent()
		if _, err := page.executeScript(`document.querySelector('#username').value = ` + strconv.Quote(username) + `; document.querySelector('#password').focus(); document.querySelector('#password').select()`); err != nil {
			t.Fatal(err)
		}
		// Type into the password field and submit with Enter so Gecko sees trusted input.
		keys := make([]map[string]string, 0, 2*(len(password)+1))
		for _, key := range password + "\uE007" {
			keys = append(keys, map[string]string{"type": "keyDown", "value": string(key)}, map[string]string{"type": "keyUp", "value": string(key)})
		}
		if err := page.remoteCall("input.performActions", map[string]any{
			"context": page.remote.context,
			"actions": []any{map[string]any{"type": "key", "id": "login-keyboard", "actions": keys}},
		}, nil); err != nil {
			t.Fatal(err)
		}
		wait(func() bool {
			raw, err := page.executeScript(`location.pathname === '/signed-in' && document.querySelector('h1')?.textContent === 'Signed in'`)
			return err == nil && raw == "true"
		})
	}
	respondToLogin := func(promptType, button string) {
		t.Helper()
		wait(func() bool {
			var popup struct {
				Ready bool
				State string
				Type  string
			}
			lastError = page.remote.session.Chrome(ctx, `
const {panel} = window.PopupNotifications;
const notification = window.PopupNotifications.getNotification('password');
const {x, y, width, height} = panel.getOuterScreenRect();
const centerX = x + width / 2 - window.mozInnerScreenX;
const centerY = y + height / 2 - window.mozInnerScreenY;
return {
  ready: !!notification && panel.state === 'open' && Services.focus.activeWindow === window &&
    centerX > 0 && centerX < window.innerWidth && centerY > 0 && centerY < window.innerHeight &&
    ChromeUtils.now() - notification.timeShown >= Services.prefs.getIntPref('security.notification_enable_delay'),
  state: panel.state, type: notification?.options.passwordNotificationType,
};
`, nil, &popup)
			lastResult = fmt.Sprintf("%+v", popup)
			return lastError == nil && popup.Ready && popup.Type == promptType
		})
		if err := page.remote.session.Chrome(ctx, `document.getElementById('password-notification')[arguments[0]].click(); return true;`, []any{button}, nil); err != nil {
			t.Fatal(err)
		}
		wait(func() bool {
			var closed bool
			lastError = page.remote.session.Chrome(ctx, `return window.PopupNotifications.panel.state === 'closed';`, nil, &closed)
			return lastError == nil && closed
		})
	}
	profile := filepath.Join(data, "mullvad", "persistent")
	browserDir := os.Getenv("SHANSHUI_MULLVAD_DIR")
	checkSavedLogin := func(password string) string {
		t.Helper()
		var id string
		wait(func() bool {
			entries, err := browserpasswords.ListMullvad(profile, browserDir)
			if err != nil || len(entries) != 1 || entries[0].Username != "fixture-user" {
				return false
			}
			id = entries[0].ID
			secret, err := browserpasswords.RevealMullvad(profile, browserDir, id)
			return err == nil && secret == password
		})
		return id
	}
	submitLogin(page, "fixture-user", "fixture-password")
	respondToLogin("password-save", "button")
	loginID := checkSavedLogin("fixture-password")
	submitLogin(page, "fixture-user", "updated-password")
	respondToLogin("password-change", "button")
	if checkSavedLogin("updated-password") != loginID {
		t.Fatal("password update replaced the saved login")
	}
	submitLogin(page, "dismissed-user", "unsaved-password")
	respondToLogin("password-save", "secondaryButton")
	checkSavedLogin("updated-password")
	var addons []struct {
		ID     string
		Active bool
	}
	if err := page.remote.session.Chrome(ctx, `const {AddonManager}=ChromeUtils.importESModule('resource://gre/modules/AddonManager.sys.mjs');return AddonManager.getAddonsByTypes(['extension']).then(addons=>addons.map(a=>({ID:a.id,Active:a.isActive})));`, nil, &addons); err != nil {
		t.Fatal(err)
	}
	active := 0
	for _, addon := range addons {
		if addon.Active {
			active++
		}
	}
	if active < 3 {
		t.Fatalf("privacy extensions missing: %+v", addons)
	}
	var diagnostics json.RawMessage
	if err := page.remote.session.Chrome(ctx, `const {PrivateBrowsingUtils}=ChromeUtils.importESModule("resource://gre/modules/PrivateBrowsingUtils.sys.mjs");return {private:PrivateBrowsingUtils.isWindowPrivate(window),auto:Services.prefs.getBoolPref("browser.privatebrowsing.autostart"),sanitize:Services.prefs.getBoolPref("privacy.sanitize.sanitizeOnShutdown"),cookie:Services.prefs.getIntPref("network.cookie.lifetimePolicy",-1)};`, nil, &diagnostics); err != nil {
		t.Fatal(err)
	}
	t.Logf("profile mode %s", diagnostics)
	currentCookie, _ := page.executeScript("document.cookie+'|'+localStorage.getItem('marker')")
	t.Logf("before close %s", currentCookie)
	host.CloseTunnel("mullvad-test")
	waitQuiet(700)
	window, err = host.OpenTunnelTab("mullvad-test", "Mullvad test", "site", origin+"/again", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return window.activeTab() != nil && !window.activeTab().home })
	page = window.activeTab().page
	wait(func() bool {
		raw, err := page.executeScript("document.cookie+'|'+localStorage.getItem('marker')")
		lastResult, lastError = raw, err
		return err == nil && strings.Contains(raw, "keep=1|keep")
	})

	// External HTTP hosts are mapped to the local fixture by the test proxy.
	// Disable HTTPS-only mode in this test session to keep the fixture HTTP-only.
	if err := page.remote.session.Chrome(ctx, `Services.prefs.setBoolPref('dom.security.https_only_mode',false);Services.prefs.setBoolPref('dom.security.https_only_mode_pbm',false);return true;`, nil, nil); err != nil {
		t.Fatal(err)
	}
	outside := "http://unknown.test/once"
	window.createBlankTab()
	foreground := window.activeTab()
	if err := page.Navigate(outside); err != nil {
		t.Fatal(err)
	}
	if page.pendingURL != outside || !page.internalPage {
		t.Fatal("unknown host did not show the application permission page")
	}
	if window.activeTab() != foreground {
		t.Fatal("background domain prompt switched away from the new tab")
	}
	window.CloseActiveTab()
	if err := host.ResolveDomainPrompt("mullvad-test", "site", outside, true, false); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		raw, err := page.executeScript("location.hostname==='unknown.test' && document.body?.querySelector('h1')?.textContent==='fixture'")
		return err == nil && raw == "true" && page.remote.documentURL == outside
	})
	if err := page.Navigate("http://unknown.test/again"); err != nil {
		t.Fatal(err)
	}
	if page.pendingURL == "" {
		t.Fatal("one-time host permission became permanent")
	}
	if err := host.ResolveDomainPrompt("mullvad-test", "site", page.pendingURL, false, false); err != nil {
		t.Fatal(err)
	}
	if !page.internalPage || page.pendingURL != "" {
		t.Fatal("domain rejection did not return to the application page")
	}
	wait(func() bool { return window.activeTab().state.CanGoBack })
	t.Logf("denied navigation retains committed document %s", page.remote.documentURL)
	window.onCommand(toolBack)
	wait(func() bool {
		lastResult = page.Source()
		return lastResult == outside && !page.internalPage
	})
	if visible, err := page.controller.GetIsVisible(); err != nil || visible {
		t.Fatalf("internal renderer still covers browser history: visible=%v error=%v", visible, err)
	}
	if err := page.Navigate(outside); err != nil {
		t.Fatal(err)
	}
	if err := host.ResolveDomainPrompt("mullvad-test", "site", outside, true, true); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return !page.remote.state.Loading && !page.internalPage })
	if err := page.Navigate("http://unknown.test/permanent"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		raw, err := page.executeScript("location.pathname==='/permanent' && document.readyState==='complete'")
		return err == nil && raw == "true"
	})
	if page.pendingURL != "" {
		t.Fatal("saved host permission prompted again")
	}
	before := host.BlockedCount()
	if _, err := page.executeScript(`const form=document.createElement('form');form.method='POST';form.action='http://other.test/post';document.body.appendChild(form);form.submit();`); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return host.BlockedCount() > before && page.internalPage })
	if page.pendingURL != "" {
		t.Fatal("unknown POST produced a replay permission prompt")
	}
	if err := page.Navigate(origin + "/again"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool {
		raw, err := page.executeScript("location.pathname==='/again' && document.readyState==='complete'")
		return err == nil && raw == "true"
	})
	before = host.BlockedCount()
	if _, err := page.executeScript("window.open('/automatic-popup')"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return host.BlockedCount() > before })
	tabCount := len(window.tabs)
	openPopup := func(target string) {
		t.Helper()
		if err := page.remoteCall("script.evaluate", map[string]any{
			"expression": "window.open(" + strconv.Quote(target) + ")", "target": map[string]any{"context": page.remote.context},
			"awaitPromise": false, "userActivation": true,
		}, nil); err != nil {
			t.Fatal(err)
		}
	}
	for count := 1; count <= 2; count++ {
		openPopup("/popup")
		wait(func() bool {
			return len(window.tabs) == tabCount+count && window.activeTab().page != nil && window.activeTab().page.remote != nil
		})
	}
	window.closeTab(window.active)
	window.closeTab(window.active)
	const popupTarget = "http://popup.test/new"
	openPopup(popupTarget)
	wait(func() bool {
		return len(window.tabs) == tabCount+1 && window.activeTab().page != nil && window.activeTab().page.pendingURL == popupTarget
	})
	window.closeTab(window.active)
	var downloadBlocked bool
	if err := page.remote.session.Chrome(ctx, `
const {DownloadIntegration}=ChromeUtils.importESModule('resource://gre/modules/DownloadIntegration.sys.mjs');
return DownloadIntegration.shouldBlockForParentalControls({source:{browsingContextId:0,url:arguments[0]}});
`, []any{origin + "/automatic-download"}, &downloadBlocked); err != nil || !downloadBlocked {
		t.Fatalf("automatic download policy failed: blocked=%v error=%v", downloadBlocked, err)
	}
	opts.KeepLogin = false
	window, err = host.OpenTunnelTab("mullvad-test", "Mullvad test", "private", origin+"/private", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	private := window.activeTab().page
	wait(func() bool {
		raw, err := private.executeScript("document.readyState==='complete' && location.pathname==='/private'")
		return err == nil && raw == "true"
	})
	raw, err := private.executeScript("document.cookie")
	if err != nil || strings.Contains(raw, "keep=1") {
		t.Fatalf("private shared persistent cookies: %q %v", raw, err)
	}
	if _, err := private.executeScript("document.cookie='temporary=1;max-age=3600;path=/'"); err != nil {
		t.Fatal(err)
	}
	if raw, err := private.executeScript("document.cookie"); err != nil || !strings.Contains(raw, "temporary=1") {
		t.Fatalf("private cookie was not set: %q %v", raw, err)
	}
	submitLogin(private, "private-user", "private-password")
	var privateSavingDisabled bool
	if err := private.remote.session.Chrome(ctx, `
return !Services.prefs.getBoolPref('signon.rememberSignons') && !window.PopupNotifications.getNotification('password');
`, nil, &privateSavingDisabled); err != nil || !privateSavingDisabled {
		t.Fatalf("temporary profile offered to save a password: %v", err)
	}

	index := window.active
	window.closeTab(index)
	window, err = host.OpenTunnelTab("mullvad-test", "Mullvad test", "private", origin+"/private-again", "local", opts)
	if err != nil {
		t.Fatal(err)
	}
	private = window.activeTab().page
	wait(func() bool {
		raw, err := private.executeScript("document.readyState==='complete' && location.pathname==='/private-again'")
		return err == nil && raw == "true"
	})
	raw, err = private.executeScript("document.cookie")
	if err != nil || strings.Contains(raw, "temporary=1") {
		t.Fatalf("private retained cookies: %q %v", raw, err)
	}

	window.closeTab(window.active)
	finalURL := origin + "/last-page?query=kept#position"
	window.navigateFromAddress(finalURL)
	wait(func() bool { return page.Source() == finalURL && !page.remote.state.Loading })
	window.emitTabsSnapshot()
	if len(latestTabs) != 1 || latestTabs[0].URL != finalURL || !latestTabs[0].KeepLogin {
		t.Fatalf("last-address snapshot incorrect: %+v", latestTabs)
	}
	saved := append([]browserprotocol.TabSnapshot(nil), latestTabs...)
	host.CloseTunnel("mullvad-test")
	opts.KeepLogin = true
	window, err = host.OpenTunnelWithOptions("mullvad-test", "Mullvad test", "connecting", opts)
	if err != nil {
		t.Fatal(err)
	}
	restore := []browserprotocol.RestoreTab{{TabSnapshot: saved[0]}}
	if err := window.restoreSessionTabs(restore); err == nil {
		t.Fatal("session restoration ran before the link was ready")
	}
	host.UpdateTunnelStatus("mullvad-test", "local")
	choices := make(chan SessionChoice, 1)
	host.onSessionChoice = func(choice SessionChoice) { choices <- choice }
	window.showSessionPrompt(len(saved))
	home := window.tabs[0].page
	waitPageText(t, home, "是否重新打开 1 个标签")
	fireScript(t, home, "document.getElementById('session-remember').checked=true;document.getElementById('session-restore').click()")
	choice := waitSessionChoice(t, choices)
	if !choice.Restore || !choice.Remember {
		t.Fatalf("restore prompt choice incorrect: %+v", choice)
	}
	window.finishSessionPrompt()
	if err := window.restoreSessionTabs(restore); err != nil {
		t.Fatal(err)
	}
	page = window.activeTab().page
	wait(func() bool { return page.Source() == finalURL && !page.remote.state.Loading })
	if len(window.tabs) != 2 || len(latestTabs) != 1 || latestTabs[0].URL != finalURL {
		t.Fatalf("restored closed tabs or lost the final URL: %+v", latestTabs)
	}

	// Delayed errors for a previous address and intentional cancellations must
	// not replace the restored document with the internal connection page.
	for _, failure := range []struct{ url, reason string }{
		{origin + "/previous-document", "NS_ERROR_NET_RESET"},
		{finalURL, "NS_BINDING_ABORTED"},
	} {
		params, _ := json.Marshal(map[string]any{
			"context": page.remote.context, "navigation": "previous-navigation",
			"errorText": failure.reason, "request": map[string]any{"url": failure.url},
		})
		host.handleMullvadEvent(page.remote.session, mullvad.Event{Method: "network.fetchError", Params: params})
		if page.internalPage {
			t.Fatalf("stale or cancelled request replaced the document: %+v", failure)
		}
	}
	// A network error document must not consume the pending retry; anchors survive the real native reload.
	target := origin + "/route-retry?round=1#section"
	outage.Store(true)
	window.setStatus("retrying")
	if err := page.Navigate(target); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return page.failure != nil && page.failure.url == target && page.failure.canRetry })
	outage.Store(false)
	window.setStatus("connected")
	wait(func() bool {
		return recovered.Load() == 1 && !page.internalPage && !page.remote.state.Loading && page.Source() == target
	})
	outage.Store(true)
	window.setStatus("retrying")
	if _, err := page.executeScript(`const form=document.createElement('form'); form.method='POST'; form.action='/form-retry'; document.body.append(form); form.submit()`); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return page.failure != nil && !page.failure.canRetry && submissions.Load() > 0 })
	sent := submissions.Load()
	outage.Store(false)
	window.setStatus("connected")
	host.processPendingRetries()
	window.NavReload()
	if page.failure == nil || submissions.Load() != sent {
		t.Fatal("recovery replayed a failed form")
	}
	evidence, _ := json.Marshal(addons)
	t.Logf("fetch, history, domain decisions, POST, popups, downloads, permissions, encrypted logins, persistence, private profiles and session restoration verified; addons=%s", evidence)
}

// Only historical tests that issue WebDriver input or inspect chrome opt into this launcher.
func useAutomationHarness(t *testing.T) {
	previous := startMullvad
	startMullvad = mullvad.StartAutomation
	t.Cleanup(func() { startMullvad = previous })
}
