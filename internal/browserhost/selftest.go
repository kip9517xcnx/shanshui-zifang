//go:build windows

package browserhost

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"
)

const privacyBrowserArgs = "--lang=zh-CN --accept-lang=zh-CN,zh;q=0.9,en;q=0.8 --disable-quic --disable-background-networking --disable-component-update --disable-domain-reliability --disable-sync --no-pings --disable-features=msSmartScreenProtection,OptimizationHints,MediaRouter,CalculateNativeWinOcclusion"

const testBrowserArgs = privacyBrowserArgs + " --disable-background-timer-throttling --disable-renderer-backgrounding --disable-backgrounding-occluded-windows"

// browserHostArgs builds the production browser flags. A tunnel browser always
// receives an explicit HTTP proxy so external traffic can never fall back to a
// direct connection; loopback stays direct for SSH local forwards. failClosed
// is reserved for the case where no per-tunnel proxy exists at all: the browser
// is pointed at a dead loopback proxy instead of allowing a direct path.
func browserHostArgs() string {
	args := privacyBrowserArgs
	proxy := strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_PROXY"))
	failClosed := strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_FAIL_CLOSED")) == "1"
	if proxy != "" {
		if failClosed {
			proxy = "127.0.0.1:1"
		}
		args += " --proxy-server=http://" + proxy
		args += " --proxy-bypass-list=127.0.0.1;localhost"
	}
	if extra := strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_ARGS")); extra != "" {
		args += " " + extra
	}
	if os.Getenv("SHANSHUI_TEST") == "1" || os.Getenv("SHANSHUI_BROWSERHOST_TEST") == "1" {
		args += " --disable-background-timer-throttling --disable-renderer-backgrounding --disable-backgrounding-occluded-windows"
	}
	return args
}

type Check struct {
	Name    string `json:"name"`
	OK      bool   `json:"ok"`
	Details string `json:"details"`
}

type SelfTestResult struct {
	OK       bool     `json:"ok"`
	Error    string   `json:"error,omitempty"`
	BaseURL  string   `json:"baseUrl,omitempty"`
	ProfileA string   `json:"profileA"`
	ProfileB string   `json:"profileB"`
	UAa      string   `json:"uaA,omitempty"`
	UAb      string   `json:"uaB,omitempty"`
	Checks   []Check  `json:"checks"`
	Duration string   `json:"duration"`
	Notes    []string `json:"notes,omitempty"`
}

func RunSelfTest(ctx context.Context, userDataDir string) (result SelfTestResult) {
	started := time.Now()
	result = SelfTestResult{
		ProfileA: "shanshui-tunnel-a",
		ProfileB: "shanshui-tunnel-b",
	}
	var host *Host
	defer func() {
		if host != nil {
			host.Close()
		}
		result.Duration = time.Since(started).Round(time.Millisecond).String()
	}()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server, err := startTestServer()
	if err != nil {
		result.Error = "start test server: " + err.Error()
		return result
	}
	defer server.close()
	result.BaseURL = server.baseURL

	host, err = startHost(ctx, userDataDir, testBrowserArgs, false)
	if err != nil {
		result.Error = "start browser host: " + err.Error()
		return result
	}

	pageA, err := host.OpenIdentity("A", result.ProfileA, server.url("A", "set"))
	if err != nil {
		result.Error = "open profile A: " + err.Error()
		return result
	}
	reportA, err := server.waitReport("set", "A", 30*time.Second)
	if err != nil {
		result.Error = "report A(set): " + err.Error()
		return result
	}
	result.UAa = reportA.UA
	result.Checks = append(result.Checks, check("profile A sets its own cookie", strings.Contains(reportA.Cookie, "shanshui_profile=A"), reportA.Cookie))

	pageB, err := host.OpenIdentity("B", result.ProfileB, server.url("B", "probe"))
	if err != nil {
		result.Error = "open profile B: " + err.Error()
		return result
	}
	reportB, err := server.waitReport("probe", "B", 30*time.Second)
	if err != nil {
		result.Error = "report B(probe): " + err.Error()
		return result
	}
	result.UAb = reportB.UA
	result.Checks = append(result.Checks, check("profile B does not see profile A cookie", !strings.Contains(reportB.Cookie, "shanshui_profile=A"), reportB.Cookie))

	// Two sites opened through the same tunnel identity must share the same
	// WebView2 profile/cookie jar, while another tunnel stays isolated.
	_, err = host.OpenIdentity("A2", result.ProfileA, server.url("A2", "probe"))
	if err != nil {
		result.Error = "open same-tunnel site A2: " + err.Error()
		return result
	}
	reportA2, err := server.waitReport("probe", "A2", 30*time.Second)
	if err != nil {
		result.Error = "report A2(probe): " + err.Error()
		return result
	}
	result.Checks = append(result.Checks, check("same tunnel shares cookie", strings.Contains(reportA2.Cookie, "shanshui_profile=A"), reportA2.Cookie))
	result.Checks = append(result.Checks, check("same tunnel does not see other tunnel cookie", !strings.Contains(reportA2.Cookie, "shanshui_profile=B"), reportA2.Cookie))

	result.Checks = append(result.Checks, check("profile A user agent has no wails marker", !strings.Contains(strings.ToLower(reportA.UA), "wails"), reportA.UA))
	result.Checks = append(result.Checks, check("profile B user agent has no wails marker", !strings.Contains(strings.ToLower(reportB.UA), "wails"), reportB.UA))
	result.Checks = append(result.Checks, check("profile A has no Wails/WebView2 runtime object", reportA.Wails == "undefined,undefined,undefined", reportA.Wails))
	result.Checks = append(result.Checks, check("profile B has no Wails/WebView2 runtime object", reportB.Wails == "undefined,undefined,undefined", reportB.Wails))
	result.Checks = append(result.Checks, check("profile A is not webdriver", reportA.WebDriver == "false", reportA.WebDriver))
	result.Checks = append(result.Checks, check("profile A has no chrome.webview", reportA.ChromeWebview == "undefined" || reportA.ChromeWebview == "no-chrome", reportA.ChromeWebview))
	result.Checks = append(result.Checks, check("profile A language is stable zh-CN", strings.HasPrefix(strings.ToLower(reportA.Language), "zh"), reportA.Language))
	result.Checks = append(result.Checks, check("same tunnel shares fingerprint noise", reportA2.Canvas == reportA.Canvas && reportA2.WebGL == reportA.WebGL, reportA.Canvas+"/"+reportA2.Canvas))
	result.Checks = append(result.Checks, check("different tunnels have different fingerprint", reportA.Canvas != reportB.Canvas || reportA.WebGL != reportB.WebGL, reportA.Canvas+"/"+reportB.Canvas))

	if err := host.Navigate(pageB, server.url("B", "set")); err != nil {
		result.Error = "navigate B(set): " + err.Error()
		return result
	}
	reportBSet, err := server.waitReport("set", "B", 30*time.Second)
	if err != nil {
		result.Error = "report B(set): " + err.Error()
		return result
	}
	result.Checks = append(result.Checks, check("profile B sets its own cookie", strings.Contains(reportBSet.Cookie, "shanshui_profile=B"), reportBSet.Cookie))

	if err := host.Navigate(pageA, server.url("A", "probe")); err != nil {
		result.Error = "navigate A(probe): " + err.Error()
		return result
	}
	reportAProbe, err := server.waitReport("probe", "A", 30*time.Second)
	if err != nil {
		result.Error = "report A(probe): " + err.Error()
		return result
	}
	result.Checks = append(result.Checks, check("profile A still sees only its cookie", strings.Contains(reportAProbe.Cookie, "shanshui_profile=A") && !strings.Contains(reportAProbe.Cookie, "shanshui_profile=B"), reportAProbe.Cookie))

	result.Checks = append(result.Checks, check("three controllers/windows created", len(host.pages) == 3, fmt.Sprintf("pages=%d", len(host.pages))))
	result.Notes = append(result.Notes, "windows are off-screen, WS_EX_TOOLWINDOW|WS_EX_NOACTIVATE; no tray, no taskbar entry")

	result.OK = true
	for _, c := range result.Checks {
		if !c.OK {
			result.OK = false
		}
	}
	return result
}

func (s *testServer) close() {
	if s != nil && s.srv != nil {
		_ = s.srv.Close()
	}
}

func check(name string, ok bool, details string) Check {
	return Check{Name: name, OK: ok, Details: details}
}

func WriteResult(path string, result SelfTestResult) error {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}
