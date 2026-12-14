//go:build windows

package browserhost

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
)

// Opt-in external acceptance test. Run on an isolated Windows desktop with a
// separate profile. Reports contain public test results and sanitized addresses.
func TestBrowserFingerprintSites(t *testing.T) {
	reportDir := os.Getenv("SHANSHUI_FINGERPRINT_REPORT")
	if reportDir == "" {
		t.Skip("external fingerprint test not requested")
	}
	if !isWebViewTestChild() {
		t.Skip("external fingerprint test requires the isolated desktop runner")
	}
	useAutomationHarness(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	engine := os.Getenv("SHANSHUI_FINGERPRINT_ENGINE")
	if engine == "" {
		engine = "mullvad"
	}
	user32.NewProc("SetProcessDpiAwarenessContext").Call(^uintptr(3))
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	if err := os.MkdirAll(reportDir, 0700); err != nil {
		t.Fatal(err)
	}
	var requestsMu sync.Mutex
	requests := map[string]int{}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := httpproxy.New(httpproxy.Options{
		Dialer: chain.DialerFunc(func(ctx context.Context, network, address string) (net.Conn, error) {
			requestsMu.Lock()
			requests[address]++
			requestsMu.Unlock()
			return (&net.Dialer{Timeout: 15 * time.Second}).DialContext(ctx, network, address)
		}),
		Allow: func(string) bool { return true },
	})
	go func() { _ = proxy.Serve(listener) }()
	defer proxy.Close()
	t.Setenv("SHANSHUI_BROWSERHOST_PROXY", listener.Addr().String())
	t.Setenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED", "")
	ctx, cancel := context.WithTimeout(context.Background(), 310*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	host, err := startHost(ctx, data, browserHostArgs(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if engine == "mullvad" {
		if err := host.enableMullvad("shanshui.exe", data); err != nil {
			t.Fatal(err)
		}
	}
	opts := PageOptions{KeepLogin: true, AllowExternal: true, DisableDomainWhitelist: true}
	window, err := host.OpenTunnelTab("fingerprint", "Fingerprint acceptance", "diagnostics", "https://browserleaks.com/javascript", "connected", opts)
	if err != nil {
		t.Fatal(err)
	}
	page := window.activeTab().page
	host.processPendingPresets()
	result := map[string]any{"engine": engine, "startedAt": time.Now().UTC().Format(time.RFC3339), "network": "isolated local HTTP CONNECT proxy with direct test egress"}
	pages := []map[string]any{}
	save := func() {
		result["pages"] = pages
		requestsMu.Lock()
		copied := map[string]int{}
		for name, count := range requests {
			copied[name] = count
		}
		requestsMu.Unlock()
		result["proxyConnections"] = copied
		encoded, _ := json.MarshalIndent(result, "", "  ")
		if err := os.WriteFile(filepath.Join(reportDir, engine+".json"), encoded, 0600); err != nil {
			t.Error(err)
		}
	}
	defer save()
	if page.remote != nil {
		var native json.RawMessage
		err := page.remote.session.Chrome(ctx, `
const {AddonManager}=ChromeUtils.importESModule('resource://gre/modules/AddonManager.sys.mjs');
return AddonManager.getAddonsByTypes(['extension']).then(addons=>({
  application:{name:Services.appinfo.name,version:Services.appinfo.version,buildID:Services.appinfo.appBuildID,vendor:Services.appinfo.vendor},
  extensions:addons.map(a=>({id:a.id,name:a.name,active:a.isActive})),
  prefs:Object.fromEntries(['privacy.resistFingerprinting','privacy.resistFingerprinting.letterboxing','privacy.resistFingerprinting.autoDeclineNoUserInputCanvasPrompts','webgl.enable-debug-renderer-info','network.proxy.failover_direct','network.trr.mode','media.peerconnection.ice.proxy_only','browser.security_level.noscript_inited'].map(name=>[name,Services.prefs.getPrefType(name)===128?Services.prefs.getBoolPref(name):Services.prefs.getPrefType(name)===64?Services.prefs.getIntPref(name):null]))
}));
`, nil, &native)
		if err != nil {
			t.Fatal(err)
		}
		result["native"] = native
	}
	tests := []struct {
		name, url string
		ready     string
		settle    time.Duration
	}{
		{"javascript", "https://browserleaks.com/javascript", `document.getElementById("js-timeZone")?.textContent.includes("/")`, 4 * time.Second},
		{"canvas", "https://browserleaks.com/canvas", `/[a-f0-9]{32}/i.test(document.getElementById("canvas-hash")?.textContent || "")`, 6 * time.Second},
		{"webgl", "https://browserleaks.com/webgl", `/[a-f0-9]{32}/i.test(document.getElementById("gl-report-hash")?.textContent || "")`, 5 * time.Second},
		{"webrtc", "https://browserleaks.com/webrtc", `document.getElementById("rtc-leak")?.textContent.includes("No Leak")`, 5 * time.Second},
		{"creepjs", "https://abrahamjuliot.github.io/creepjs/", `!!globalThis.Fingerprint?.workerScope`, 5 * time.Second},
	}
	if selection := os.Getenv("SHANSHUI_FINGERPRINT_PAGES"); selection != "" {
		filtered := tests[:0]
		for _, test := range tests {
			if strings.Contains(","+selection+",", ","+test.name+",") {
				filtered = append(filtered, test)
			}
		}
		tests = filtered
	}
	for index, test := range tests {
		if index > 0 || test.url != "https://browserleaks.com/javascript" {
			if err := page.Navigate(test.url); err != nil {
				pages = append(pages, map[string]any{"name": test.name, "error": err.Error()})
				save()
				continue
			}
		}
		deadline := time.Now().Add(30 * time.Second)
		loaded := false
		for time.Now().Before(deadline) {
			host.processMullvadEvents()
			raw, err := page.executeScript(test.ready)
			if err == nil && raw == "true" {
				loaded = true
				break
			}
			pumpOnce()
			time.Sleep(15 * time.Millisecond)
		}
		until := time.Now().Add(test.settle)
		for time.Now().Before(until) {
			host.processMullvadEvents()
			pumpOnce()
			time.Sleep(15 * time.Millisecond)
		}
		raw, err := page.executeScript(fingerprintProbeScript)
		entry := map[string]any{"name": test.name, "requestedURL": test.url, "loaded": loaded}
		if err != nil {
			entry["error"] = err.Error()
		} else {
			var probe map[string]any
			if err := json.Unmarshal([]byte(raw), &probe); err != nil {
				entry["error"] = err.Error()
			} else {
				entry["probe"] = probe
			}
		}
		if page.remote != nil && (test.name == "javascript" || test.name == "canvas" || test.name == "creepjs") {
			var screenshot struct {
				Data string `json:"data"`
			}
			shotCtx, shotCancel := context.WithTimeout(ctx, 8*time.Second)
			err := page.remote.session.Call(shotCtx, "browsingContext.captureScreenshot", map[string]any{"context": page.remote.context, "origin": "document"}, &screenshot)
			shotCancel()
			if err == nil {
				image, decodeErr := base64.StdEncoding.DecodeString(screenshot.Data)
				if decodeErr == nil {
					_ = os.WriteFile(filepath.Join(reportDir, engine+"-"+test.name+".png"), image, 0600)
				}
			} else {
				entry["screenshotError"] = err.Error()
			}
		}
		pages = append(pages, entry)
		save()
		t.Logf("%s %s loaded=%t", engine, test.name, loaded)
	}

	if engine == "mullvad" {
		if err := proxy.Close(); err != nil {
			t.Fatal(err)
		}
		if err := page.Navigate("https://browserleaks.com/javascript?proxy-disconnected=1"); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(18 * time.Second)
		for time.Now().Before(deadline) && !page.internalPage {
			host.processMullvadEvents()
			pumpOnce()
			time.Sleep(15 * time.Millisecond)
		}
		result["proxyDisconnectBlocked"] = page.internalPage && page.failure != nil
		if !page.internalPage || page.failure == nil {
			t.Error("proxy shutdown did not produce the connection error page")
		}
	}
	if len(pages) != len(tests) {
		t.Fatal("fingerprint pages incomplete")
	}
	for _, entry := range pages {
		if entry["loaded"] != true {
			t.Errorf("%v website did not finish loading", entry["name"])
		}
		probe, ok := entry["probe"].(map[string]any)
		if !ok {
			t.Errorf("%v no browser result", entry["name"])
			continue
		}
		navigator, _ := probe["navigator"].(map[string]any)
		ua, _ := navigator["userAgent"].(string)
		expected := "Firefox/"
		if engine != "mullvad" {
			expected = "Edg/"
		}
		if !strings.Contains(ua, expected) {
			t.Errorf("%v engine mismatch %s", entry["name"], ua)
		}

		if engine == "mullvad" {
			timezone, _ := probe["timezone"].(map[string]any)
			if timezone["offset"] != float64(0) {
				t.Errorf("%v timezone was not normalized: %+v", entry["name"], timezone)
			}
			canvas, _ := probe["canvas"].(map[string]any)
			if canvas["first"] == canvas["repeat"] {
				t.Errorf("%v canvas readbacks stayed identical: %+v", entry["name"], canvas)
			}
			webgl, _ := probe["webgl"].(map[string]any)
			if webgl["unmaskedRenderer"] != "Mozilla" {
				t.Errorf("%v hardware renderer was exposed: %+v", entry["name"], webgl)
			}
			webrtc, _ := probe["webrtc"].(map[string]any)
			if webrtc["error"] != "NotAllowedError" {
				t.Errorf("%v WebRTC default was not blocked: %+v", entry["name"], webrtc)
			}
			if entry["name"] == "creepjs" {
				creep, _ := probe["creep"].(map[string]any)
				worker, _ := creep["worker"].(map[string]any)
				if worker["hardwareConcurrency"] != navigator["hardwareConcurrency"] || worker["timezoneLocation"] != timezone["zone"] || worker["userAgent"] != navigator["userAgent"] {
					t.Errorf("worker privacy values differ from the document: %+v", worker)
				}
			}
		}
	}
	t.Logf("external report written to %s", filepath.Join(reportDir, engine+".json"))
}

const fingerprintProbeScript = `(()=>{
  const attempt = fn => {try{return fn()}catch(error){return {error:error.name,message:error.message}}};
  const hash = value => {let h=2166136261;for(let i=0;i<value.length;i++){h^=value.charCodeAt(i);h=Math.imul(h,16777619)}return (h>>>0).toString(16)};
  const canvas=()=>{const c=document.createElement('canvas');c.width=280;c.height=50;const x=c.getContext('2d');x.fillStyle='#f60';x.fillRect(20,2,200,30);x.font='16px Arial';x.fillStyle='#069';x.fillText('Shanshui privacy validation 2026',2,25);return c};
  const c=canvas();
  const webgl=attempt(()=>{const x=document.createElement('canvas').getContext('webgl');if(!x)return null;const ext=x.getExtension('WEBGL_debug_renderer_info');return {vendor:x.getParameter(x.VENDOR),renderer:x.getParameter(x.RENDERER),debugAvailable:!!ext,unmaskedVendor:ext?x.getParameter(ext.UNMASKED_VENDOR_WEBGL):null,unmaskedRenderer:ext?x.getParameter(ext.UNMASKED_RENDERER_WEBGL):null}});
  const text=(document.body?.innerText||'').replace(/(IPv[46] Address)[^\n]*/g,'$1 [redacted-ip]').replace(/\b(?:\d{1,3}\.){3}\d{1,3}\b/g,'[redacted-ip]').slice(0,42000);
  return {url:location.href,title:document.title,ready:document.readyState,text,
    navigator:{userAgent:navigator.userAgent,platform:navigator.platform,oscpu:navigator.oscpu,vendor:navigator.vendor,webdriver:navigator.webdriver,hardwareConcurrency:navigator.hardwareConcurrency,deviceMemory:navigator.deviceMemory,language:navigator.language,languages:Array.from(navigator.languages),globalPrivacyControl:navigator.globalPrivacyControl,plugins:Array.from(navigator.plugins,p=>p.name)},
    timezone:{zone:Intl.DateTimeFormat().resolvedOptions().timeZone,offset:new Date().getTimezoneOffset()},
    screen:{width:screen.width,height:screen.height,availWidth:screen.availWidth,availHeight:screen.availHeight,innerWidth,innerHeight,outerWidth,outerHeight,devicePixelRatio},
    canvas:attempt(()=>({first:hash(c.toDataURL()),repeat:hash(c.toDataURL()),fresh:hash(canvas().toDataURL())})),
    webgl,webrtc:attempt(()=>{const p=new RTCPeerConnection();p.close();return 'created'}),
    creep: globalThis.Fingerprint ? {worker:globalThis.Fingerprint.workerScope,headless:globalThis.Fingerprint.headless,resistance:globalThis.Fingerprint.resistance,lies:globalThis.Fingerprint.lies} : null,
    notifications:typeof Notification==='undefined'?'unsupported':Notification.permission,
    css: {moz:CSS.supports('-moz-appearance','none'),webkit:CSS.supports('-webkit-appearance','none')}
  };
})()`
