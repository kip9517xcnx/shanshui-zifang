package desktop

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
)

func TestGeneratedBrowserExecutableRole(t *testing.T) {
	root := t.TempDir()
	digest := strings.Repeat("a7", sha256.Size)
	for _, test := range []struct {
		path       string
		controller bool
	}{
		{filepath.Join(root, "runtime", "browser", digest, "shanshui-browser.exe"), true},
		{filepath.Join(root, "Runtime", "Browser", strings.ToUpper(digest), "SHANSHUI-BROWSER.EXE"), true},
		{filepath.Join(root, "shanshui-browser.exe"), false},
		{filepath.Join(root, "runtime", "browser", digest, "山水.exe"), false},
		{filepath.Join(root, "backups", "browser", digest, "shanshui-browser.exe"), false},
		{filepath.Join(root, "runtime", "browser", "v1", "shanshui-browser.exe"), false},
		{filepath.Join(root, "runtime", "browser", strings.Repeat("zz", sha256.Size), "shanshui-browser.exe"), false},
	} {
		if got := isGeneratedBrowserExecutable(test.path); got != test.controller {
			t.Errorf("controller role for %q = %t, want %t", test.path, got, test.controller)
		}
	}
}

func TestBrowserExecutablePublishesReusesAndRepairs(t *testing.T) {
	directory := t.TempDir()
	executable := filepath.Join(directory, "山水.exe")
	data := []byte("browser controller compiled into manager")
	if err := os.WriteFile(executable, data, 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := ensureBrowserExecutable(executable)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	want := filepath.Join(directory, "runtime", "browser", fmt.Sprintf("%x", sum), "shanshui-browser.exe")
	if path != want {
		t.Fatalf("controller path %q, want %q", path, want)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	reused, err := ensureBrowserExecutable(executable)
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(reused)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("valid controller was rewritten")
	}
	for _, remove := range []bool{false, true} {
		if remove {
			err = os.Remove(path)
		} else {
			err = os.WriteFile(path, []byte("interrupted or damaged copy"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		if _, err := ensureBrowserExecutable(executable); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("controller repair returned %q, %v", got, err)
		}
	}
}

func TestBrowserExecutableUpgradePreservesPreviousVersion(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "shanshui.exe")
	oldData := []byte("previous manager")
	if err := os.WriteFile(executable, oldData, 0o600); err != nil {
		t.Fatal(err)
	}
	previous, err := ensureBrowserExecutable(executable)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the previous controller open while the updated manager prepares its copy.
	opened, err := os.Open(previous)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()
	if err := os.WriteFile(executable, []byte("updated manager"), 0o600); err != nil {
		t.Fatal(err)
	}
	current, err := ensureBrowserExecutable(executable)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(previous)
	if current == previous || err != nil || !bytes.Equal(got, oldData) {
		t.Fatalf("previous controller changed during upgrade, current=%q previous=%q data=%q err=%v", current, previous, got, err)
	}
}

func TestControllerCopyModuleIdentities(t *testing.T) {
	for _, fixture := range []struct {
		name       string
		modulePath string
		accepted   bool
	}{
		{"current", "github.com/shanshuiapi/shanshui-zifang", true},
		{"legacy", "github.com/shanshui/shanshui", true},
		{"unrelated", "example.com/unrelated", false},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			directory := t.TempDir()
			if err := os.WriteFile(filepath.Join(directory, "go.mod"), []byte("module "+fixture.modulePath+"\n\ngo 1.26.0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(directory, "main.go"), []byte("package main\n\nfunc main() {}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			executable := filepath.Join(directory, "controller.exe")
			command := exec.Command("go", "build", "-mod=readonly", "-trimpath", "-o", executable, ".")
			command.Dir = directory
			command.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=")
			if output, err := command.CombinedOutput(); err != nil {
				t.Fatalf("build controller fixture: %v\n%s", err, output)
			}
			data, err := os.ReadFile(executable)
			if err != nil {
				t.Fatal(err)
			}
			digest := fmt.Sprintf("%x", sha256.Sum256(data))
			for _, candidate := range []string{digest, strings.Repeat("0", sha256.Size*2)} {
				file, err := os.Open(executable)
				if err != nil {
					t.Fatal(err)
				}
				accepted := isControllerCopy(file, candidate)
				file.Close()
				if want := fixture.accepted && candidate == digest; accepted != want {
					t.Errorf("controller identity %q with digest %q accepted = %t, want %t", fixture.modulePath, candidate, accepted, want)
				}
			}
		})
	}
}

func TestBrowserExecutableConcurrentPreparation(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "shanshui.exe")
	data := []byte("manager shared by independent browser instances")
	if err := os.WriteFile(executable, data, 0o600); err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	for range 8 {
		workers.Go(func() {
			path, err := ensureBrowserExecutable(executable)
			if err != nil {
				t.Error(err)
				return
			}
			got, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("published partial controller %q, %v", got, err)
			}
		})
	}
	workers.Wait()
}

// Run with the shipped manager and pinned runtime on a disposable desktop.
// Both browser processes must start from its generated nested copy.
func TestPackagedBrowserExecutable(t *testing.T) {
	manager := os.Getenv("SHANSHUI_PACKAGED_TEST_EXE")
	runtimeDir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if manager == "" || runtimeDir == "" {
		t.Skip("requires a built manager and the pinned runtime on a disposable desktop")
	}
	base := t.TempDir()
	source := filepath.Join(base, "山水 主程序.exe")
	data, err := os.ReadFile(manager)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, data, 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := ensureBrowserExecutable(source)
	if err != nil {
		t.Fatal(err)
	}
	// Moving the controller must use the explicit engine directory and return
	// before management startup or any WebView2 runtime discovery.
	t.Setenv("SHANSHUI_MULLVAD_DIR", filepath.Join(base, "missing-inherited-kernel"))
	t.Setenv("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER", filepath.Join(base, "missing-webview2"))
	reports := make(chan string, 4)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/report" {
			reports <- r.URL.RawQuery
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, `<!doctype html><title>内置浏览器</title><script>
fetch('/report?'+encodeURIComponent(document.cookie+'|'+(localStorage.getItem('profile')||'')));
document.cookie='profile=seed; Max-Age=3600; Path=/';localStorage.setItem('profile','seed');
</script><p>内置浏览器</p>`)
	}))
	defer fixture.Close()
	var pids []int
	hosts := make(map[string]*browserclient.Host)
	for _, id := range []string{"packaged-A", "packaged-B", "packaged-A"} {
		expected := "%7C"
		if previous := hosts[id]; previous != nil {
			previous.Close()
			expected = "profile%3Dseed%7Cseed"
		}
		host, err := browserclient.StartWithOptions(executable, browserclient.Options{
			InstanceID: id, UserData: filepath.Join(base, "profiles", id),
			RuntimeDir: runtimeDir, Visible: true, FailClosed: true,
			OnLog: func(line string) { t.Log(line) },
		})
		if err != nil {
			t.Fatal(id, err)
		}
		t.Cleanup(host.Close)
		hosts[id] = host
		pids = append(pids, host.PID())
		if _, err := host.Stats(); err != nil {
			t.Fatal(id, err)
		}
		if err := host.OpenTunnelTab(id, "内置浏览器", "本机验收", fixture.URL, "local", browserclient.TabOptions{KeepLogin: true, LocalOrigins: []string{fixture.URL}}); err != nil {
			t.Fatal(id, err)
		}
		select {
		case report := <-reports:
			if report != expected {
				t.Fatalf("browser %s profile report %q, want %q", id, report, expected)
			}
		case <-time.After(20 * time.Second):
			t.Fatal(id, "did not load the local fixture")
		}
	}
	if pids[0] == pids[1] || pids[1] == pids[2] {
		t.Fatal("independent browsers shared a controller process")
	}
	for _, directory := range []string{base, filepath.Dir(executable)} {
		if _, err := os.Stat(filepath.Join(directory, "data")); !os.IsNotExist(err) {
			t.Fatalf("browser entry initialized management data in %s: %v", directory, err)
		}
	}
	t.Logf("generated controller %s started independent browser processes %v", executable, pids)
}
