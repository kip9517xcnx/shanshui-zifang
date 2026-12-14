package mullvadruntime

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func fixtureFiles(buildID string) map[string]string {
	return map[string]string{"mullvadbrowser.exe": "runtime", "xul.dll": "runtime", "mozglue.dll": "runtime", "omni.ja": "runtime", "browser/omni.ja": "runtime", "application.ini": "[App]\nBuildID=" + buildID + "\n"}
}

func fixtureRelease(buildID string) Release {
	release := Required()
	release.BuildID = buildID
	release.Files = map[string]string{}
	for name, data := range fixtureFiles(buildID) {
		release.Files[name] = fmt.Sprintf("%x", sha256.Sum256([]byte(data)))
	}
	return release
}

func fixtureRuntime(directory string, release Release) error {
	for name, data := range fixtureFiles(release.BuildID) {
		path := filepath.Join(directory, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(data), 0644); err != nil {
			return err
		}
	}
	return nil
}

func TestCheckManuallySuppliedRuntime(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "Browser")
	release := fixtureRelease("fixture")
	if err := fixtureRuntime(directory, release); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(directory, fixtureRelease("fixture")); err != nil {
		t.Fatalf("manual runtime rejected: %v", err)
	}
	if err := os.Remove(filepath.Join(directory, "xul.dll")); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(directory, fixtureRelease("fixture")); err == nil {
		t.Fatal("incomplete runtime accepted")
	}
	release.BuildID = "old-build"
	if err := fixtureRuntime(directory, release); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(directory, fixtureRelease("fixture")); err == nil {
		t.Fatal("different browser build accepted")
	}
}

func TestRuntimeStatusDistinguishesMissingUnknownAndDamaged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Browser")
	manager := New(dir, nil, nil)
	if got := manager.Status(); got.Phase != "missing" || got.InstalledVersion != "" {
		t.Fatal(got)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ version, phase string }{
		{"99.9.9", "incompatible"}, {Required().Version, "failed"}, {decodeRelease(previousJSON).Version, "failed"},
	} {
		if err := os.WriteFile(filepath.Join(dir, "version.json"), []byte(fmt.Sprintf("{\"version\":%q}", tc.version)), 0600); err != nil {
			t.Fatal(err)
		}
		if got := manager.Status(); got.Phase != tc.phase || got.InstalledVersion != tc.version || got.Error == "" {
			t.Fatal(got)
		}
		if _, err := VerifyBrowser(dir); err == nil {
			t.Fatal("version label authorized an incomplete browser")
		}
	}
}

// Uses the unmodified official installer and the embedded extractor. Set the
// opt-in archive path to exercise a real installation without repeated downloads.
func TestPrepareOfficialRuntime(t *testing.T) {
	archive := os.Getenv("SHANSHUI_MULLVAD_ARCHIVE")
	if archive == "" {
		t.Skip("official installer not configured")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, archive) }))
	defer server.Close()
	states := make(chan Progress, 128)
	dir := filepath.Join(t.TempDir(), "Browser")
	r := Required()
	r.URL = server.URL
	manager := newManager(dir, r, func(state Progress) { states <- state }, nil)
	manager.Start()
	timer := time.NewTimer(2 * time.Minute)
	defer timer.Stop()
	for {
		select {
		case state := <-states:
			t.Logf("%s %d / %d", state.Phase, state.Downloaded, state.Total)
			if state.Phase == "failed" {
				t.Fatal(state.Error)
			}
			if state.Phase == "ready" {
				if err := Check(dir); err != nil {
					t.Fatal(err)
				}
				return
			}
		case <-timer.C:
			manager.Cancel()
			t.Fatal("official preparation timed out")
		}
	}
}
