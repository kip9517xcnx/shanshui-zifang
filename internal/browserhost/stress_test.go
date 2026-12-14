//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestStressEightWindowsTwentyCycles(t *testing.T) {
	if os.Getenv("SHANSHUI_STRESS") != "1" {
		t.Skip("set SHANSHUI_STRESS=1 to run the 8-window/20-cycle stress test")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("page:" + r.Host + r.URL.Path))
	}))
	defer server.Close()
	proxy := startRoutingProxy(t, server.Listener.Addr().String())

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	dataDir := webViewDataDir(t)
	host, err := startHost(ctx, dataDir, proxyHostArgs(proxy), false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()

	pages := make([]*Page, 0, 8)
	for i := 0; i < 8; i++ {
		url := fmt.Sprintf("http://win%d.test/", i)
		page, err := host.OpenWithOptions(PageOptions{
			SiteName: fmt.Sprintf("win-%d", i), Identity: fmt.Sprintf("tunnel-%d", i),
			URL: url, KeepLogin: true,
		})
		if err != nil {
			t.Fatalf("open window %d: %v", i, err)
		}
		waitPageText(t, page, "page:win"+strconv.Itoa(i)+".test/")
		pages = append(pages, page)
	}
	count, memory := webViewResourceUsage(dataDir)
	t.Logf("8 windows: webview2 processes=%d workingSet=%s", count, formatMiB(memory))

	for _, page := range pages {
		host.ReleasePage(page)
	}
	for i := 0; i < 1; i++ {
		waitQuiet(250)
	}
	for i := 0; i < 20; i++ {
		page, err := host.OpenWithOptions(PageOptions{
			SiteName: "cycle", Identity: "tunnel-cycle", URL: "http://cycle.test/", KeepLogin: true,
		})
		if err != nil {
			t.Fatalf("cycle %d open: %v", i, err)
		}
		waitPageText(t, page, "page:cycle.test/")
		host.ReleasePage(page)
		waitQuiet(30)
	}
	waitQuiet(500)
	count, memory = webViewResourceUsage(dataDir)
	t.Logf("after 20 cycles: webview2 processes=%d workingSet=%s", count, formatMiB(memory))
}

func formatMiB(bytes int64) string {
	return fmt.Sprintf("%.1f MiB", float64(bytes)/(1024*1024))
}

func webViewResourceUsage(marker string) (int, int64) {
	script := `$m=$env:SHANSHUI_UDF; $p=Get-CimInstance Win32_Process -Filter "Name='msedgewebview2.exe'" | Where-Object { $_.CommandLine -and $_.CommandLine.Contains($m) }; $sum=($p | Measure-Object WorkingSetSize -Sum).Sum; "$($p.Count) $sum"`
	cmd := exec.Command("powershell", "-NoProfile", "-Command", script)
	cmd.Env = append(os.Environ(), "SHANSHUI_UDF="+marker)
	out, err := cmd.Output()
	if err != nil {
		return -1, 0
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) != 2 {
		return -1, 0
	}
	count, _ := strconv.Atoi(fields[0])
	memory, _ := strconv.ParseInt(fields[1], 10, 64)
	return count, memory
}
