//go:build windows

package browserhost

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// runIsolatedWebViewTest runs one WebView2 integration test in a fresh process.
// Creating and tearing down several WebView2 environments in one test process
// is not stable (leftover browser processes can race the next environment), so
// each integration test re-executes the test binary with a single -test.run.
func runIsolatedWebViewTest(t *testing.T) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("locate test executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^"+t.Name()+"$", "-test.v", "-test.timeout=180s")
	cmd.Env = append(os.Environ(), "SHANSHUI_WEBVIEW_TEST_CHILD=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("isolated WebView2 test failed: %v\n%s", err, out)
	}
	t.Logf("isolated WebView2 test output:\n%s", out)
}

func isWebViewTestChild() bool {
	return os.Getenv("SHANSHUI_WEBVIEW_TEST_CHILD") == "1"
}

// webViewDataDir keeps WebView2 files outside testing.T's TempDir cleanup,
// because browser processes can briefly retain locks after Host.Close.
func webViewDataDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "shanshui-webview-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for i := 0; i < 40; i++ {
			if err := os.RemoveAll(dir); err == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Logf("could not remove WebView2 test data dir %s (process may still be exiting)", dir)
	})
	return dir
}
