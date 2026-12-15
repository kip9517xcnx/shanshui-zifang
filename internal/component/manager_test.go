package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func fixtureRelease(version string) Package {
	return Package{Version: version, Bytes: 100, Root: "Browser", ArchivePrefix: "fixture", Extension: ".exe", Check: func(dir string) error {
		data, err := os.ReadFile(filepath.Join(dir, "version"))
		if err != nil {
			return err
		}
		if string(data) != version {
			return fmt.Errorf("wrong version %s", data)
		}
		return nil
	}}
}
func fixtureRuntime(dir string, r Package) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "version"), []byte(r.Version), 0644)
}
func fixtureManager(dir string, notify func(Progress)) *Manager {
	return New(dir, fixtureRelease("fixture"), notify)
}

func waitPhase(t *testing.T, states <-chan Progress, phase string) []string {
	t.Helper()
	var phases []string
	timer := time.NewTimer(8 * time.Second)
	defer timer.Stop()
	for {
		select {
		case state := <-states:
			phases = append(phases, state.Phase)
			if state.Phase == phase {
				return phases
			}
			if state.Phase == "failed" && phase != "failed" {
				t.Fatalf("preparation failed: %s", state.Error)
			}
		case <-timer.C:
			t.Fatalf("waiting for %s, received %v", phase, phases)
		}
	}
}

func TestExistingRuntimeDoesNotDownload(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.WriteHeader(500) }))
	defer server.Close()
	directory := filepath.Join(t.TempDir(), "Browser")
	if err := fixtureRuntime(directory, fixtureRelease("fixture")); err != nil {
		t.Fatal(err)
	}
	states := make(chan Progress, 32)
	manager := fixtureManager(directory, func(state Progress) { states <- state })
	manager.release.URL = server.URL
	if manager.Status().Phase != "ready" {
		t.Fatal("existing runtime not detected")
	}
	manager.Start()
	waitPhase(t, states, "ready")
	if requests.Load() != 0 {
		t.Fatal("existing runtime triggered a download")
	}
}

func TestPreparationPhasesAndAtomicReplacement(t *testing.T) {
	payload := []byte("official package fixture")
	sum := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(payload) }))
	defer server.Close()
	directory := filepath.Join(t.TempDir(), "mullvad", "Browser")
	old := fixtureRelease("old")
	if err := fixtureRuntime(directory, old); err != nil {
		t.Fatal(err)
	}
	states := make(chan Progress, 32)
	manager := fixtureManager(directory, func(state Progress) { states <- state })
	manager.release.URL, manager.release.SHA256 = server.URL, hex.EncodeToString(sum[:])
	manager.release.Bytes = int64(len(payload))
	manager.release.Extract = func(ctx context.Context, archive, stage string) error {
		// Original files are usable until the new extraction has passed validation.
		if err := old.Check(directory); err != nil {
			return err
		}
		return fixtureRuntime(filepath.Join(stage, "Browser"), manager.release)
	}
	manager.Start()
	phases := waitPhase(t, states, "ready")
	var distinct []string
	for _, phase := range phases {
		if len(distinct) == 0 || distinct[len(distinct)-1] != phase {
			distinct = append(distinct, phase)
		}
	}
	want := []string{"checking", "downloading", "verifying", "extracting", "installing", "ready"}
	if !reflect.DeepEqual(distinct, want) {
		t.Fatalf("phases = %v", phases)
	}
	if err := fixtureRelease("fixture").Check(directory); err != nil {
		t.Fatal(err)
	}
	marker, err := os.ReadFile(filepath.Join(filepath.Dir(directory), "runtime.version"))
	if err != nil || strings.TrimSpace(string(marker)) != fixtureRelease("fixture").Version {
		t.Fatalf("version marker = %q, %v", marker, err)
	}
	entries, err := os.ReadDir(filepath.Dir(directory))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".install-") {
			t.Fatal("temporary installation was retained")
		}
	}
}

func TestFailedPreparationPreservesOriginalRuntime(t *testing.T) {
	for _, failure := range []string{"http", "hash", "extraction", "tampered-stage"} {
		t.Run(failure, func(t *testing.T) {
			payload := []byte("package")
			sum := sha256.Sum256(payload)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if failure == "http" {
					w.WriteHeader(503)
					return
				}
				_, _ = w.Write(payload)
			}))
			defer server.Close()
			directory := filepath.Join(t.TempDir(), "Browser")
			old := fixtureRelease("old")
			if err := fixtureRuntime(directory, old); err != nil {
				t.Fatal(err)
			}
			states := make(chan Progress, 32)
			manager := fixtureManager(directory, func(state Progress) { states <- state })
			manager.release.URL, manager.release.SHA256 = server.URL, hex.EncodeToString(sum[:])
			manager.release.Bytes = int64(len(payload))
			if failure == "hash" {
				manager.release.SHA256 = strings.Repeat("0", 64)
			}
			var extractions int
			manager.release.Extract = func(ctx context.Context, archive, stage string) error {
				extractions++
				if failure == "tampered-stage" {
					if err := fixtureRuntime(filepath.Join(stage, "Browser"), manager.release); err != nil {
						return err
					}
					return os.WriteFile(filepath.Join(stage, "Browser", "version"), []byte("changed"), 0644)
				}
				return os.Mkdir(filepath.Join(stage, "Browser"), 0755)
			}
			manager.Start()
			waitPhase(t, states, "failed")
			if manager.Status().Error == "" {
				t.Fatal("failure has no explanation")
			}
			if err := old.Check(directory); err != nil {
				t.Fatalf("original runtime changed: %v", err)
			}
			if (failure == "http" || failure == "hash") && extractions != 0 {
				t.Fatal("unverified archive reached the extractor")
			}
		})
	}
}

func TestCancellationSharedDownloadAndRetry(t *testing.T) {
	payload := bytes.Repeat([]byte("package"), 1<<18)
	sum := sha256.Sum256(payload)
	var requests atomic.Int32
	var resumedAt atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `"fixture-v1"`)
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(payload)-1, len(payload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(payload[:512<<10])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		var offset int64
		_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &offset)
		if offset > 0 {
			resumedAt.Store(offset)
		}
		http.ServeContent(w, r, "package.exe", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer server.Close()
	directory := filepath.Join(t.TempDir(), "Browser")
	states := make(chan Progress, 64)
	manager := fixtureManager(directory, func(state Progress) { states <- state })
	manager.connections = 1
	manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
	manager.Start()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
waitPartial:
	for {
		select {
		case state := <-states:
			if state.Phase == "failed" {
				t.Fatal(state.Error)
			}
			if state.Phase == "downloading" && state.Downloaded >= 512<<10 {
				break waitPartial
			}
		case <-timer.C:
			t.Fatal("partial download was not written")
		}
	}
	manager.Start()
	if requests.Load() != 1 {
		t.Fatal("multiple users started multiple downloads")
	}
	manager.Close()
	waitPhase(t, states, "cancelled")
	if _, err := os.Stat(directory); !os.IsNotExist(err) {
		t.Fatal("cancelled task installed a browser")
	}
	for _, name := range []string{manager.archivePath() + ".part", manager.archivePath() + ".part.json"} {
		if _, err := os.Stat(name); err != nil {
			t.Fatalf("cancelled download cache %s: %v", name, err)
		}
	}
	// A fresh manager models restarting the app after an interrupted download.
	resumed := fixtureManager(directory, func(state Progress) { states <- state })
	resumed.release = manager.release
	resumed.connections = 1
	resumed.release.Extract = func(ctx context.Context, archive, stage string) error {
		return fixtureRuntime(filepath.Join(stage, "Browser"), resumed.release)
	}
	resumed.Start()
	waitPhase(t, states, "ready")
	if resumedAt.Load() != 512<<10 {
		t.Fatalf("resumed offset=%d", resumedAt.Load())
	}
	if fixtureManager(directory, nil).Status().Phase != "ready" {
		t.Fatal("installed runtime was not reusable after restart")
	}
	for _, name := range []string{manager.archivePath(), manager.archivePath() + ".part", manager.archivePath() + ".part.json"} {
		if _, err := os.Stat(name); !os.IsNotExist(err) {
			t.Fatalf("successful install retained package cache %s", name)
		}
	}
}

func TestVerifiedPackageReusedAfterExtractionFailure(t *testing.T) {
	payload := []byte("package")
	sum := sha256.Sum256(payload)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); _, _ = w.Write(payload) }))
	defer server.Close()
	directory := filepath.Join(t.TempDir(), "Browser")
	states := make(chan Progress, 64)
	manager := fixtureManager(directory, func(state Progress) { states <- state })
	manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
	manager.release.Extract = func(context.Context, string, string) error { return fmt.Errorf("fixture extraction failed") }
	manager.Start()
	waitPhase(t, states, "failed")
	info, err := os.Stat(manager.archivePath())
	if err != nil || info.Size() != int64(len(payload)) {
		t.Fatalf("verified package lost after extraction failure: %v", err)
	}
	manager.release.Extract = func(ctx context.Context, archive, stage string) error {
		return fixtureRuntime(filepath.Join(stage, "Browser"), manager.release)
	}
	manager.Start()
	waitPhase(t, states, "ready")
	if requests.Load() != 1 {
		t.Fatal("verified package was downloaded again")
	}
}

func TestInterruptedConnectionResumes(t *testing.T) {
	payload := bytes.Repeat([]byte("package"), 1024)
	sum := sha256.Sum256(payload)
	var requests atomic.Int32
	var resumedAt atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && requests.Add(1) == 1 {
			w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
			_, _ = w.Write(payload[:1024])
			return
		}
		if r.Method == http.MethodGet {
			var offset int64
			_, _ = fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &offset)
			resumedAt.Store(offset)
		}
		http.ServeContent(w, r, "package.exe", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	states := make(chan Progress, 64)
	manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), func(state Progress) { states <- state })
	manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
	manager.release.Extract = func(ctx context.Context, archive, stage string) error {
		return fixtureRuntime(filepath.Join(stage, "Browser"), manager.release)
	}
	// Preserve the sequential cache format written by previous releases.
	if err := os.MkdirAll(filepath.Dir(manager.archivePath()), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manager.archivePath(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	manager.Start()
	waitPhase(t, states, "failed")
	manager.Start()
	waitPhase(t, states, "ready")
	if resumedAt.Load() != 1024 {
		t.Fatalf("resumed offset=%d", resumedAt.Load())
	}
}

func TestServerWithoutRangeRestartsPartialFile(t *testing.T) {
	payload := []byte("official package")
	sum := sha256.Sum256(payload)
	var rangeHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(payload)))
		if r.Method == http.MethodGet {
			rangeHeader = r.Header.Get("Range")
			_, _ = w.Write(payload)
		}
	}))
	defer server.Close()
	states := make(chan Progress, 64)
	manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), func(state Progress) { states <- state })
	manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
	manager.release.Extract = func(ctx context.Context, archive, stage string) error {
		return fixtureRuntime(filepath.Join(stage, "Browser"), manager.release)
	}
	if err := os.MkdirAll(filepath.Dir(manager.archivePath()), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manager.archivePath(), payload[:3], 0600); err != nil {
		t.Fatal(err)
	}
	manager.Start()
	waitPhase(t, states, "ready")
	if rangeHeader != "" {
		t.Fatalf("server without range support received %q", rangeHeader)
	}
}

func TestCorruptCachedPackageCanRetry(t *testing.T) {
	payload := []byte("official package")
	sum := sha256.Sum256(payload)
	for _, corrupt := range [][]byte{bytes.Repeat([]byte("x"), len(payload)), bytes.Repeat([]byte("x"), len(payload)+1)} {
		t.Run(fmt.Sprint(len(corrupt)), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); _, _ = w.Write(payload) }))
			defer server.Close()
			states := make(chan Progress, 64)
			manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), func(state Progress) { states <- state })
			manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
			manager.release.Extract = func(ctx context.Context, archive, stage string) error {
				return fixtureRuntime(filepath.Join(stage, "Browser"), manager.release)
			}
			if err := os.MkdirAll(filepath.Dir(manager.archivePath()), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(manager.archivePath(), corrupt, 0600); err != nil {
				t.Fatal(err)
			}
			manager.Start()
			waitPhase(t, states, "failed")
			if _, err := os.Stat(manager.archivePath()); !os.IsNotExist(err) {
				t.Fatal("corrupt cache was retained")
			}
			manager.Start()
			waitPhase(t, states, "ready")
			if requests.Load() != 1 {
				t.Fatalf("retry requests=%d", requests.Load())
			}
		})
	}
}

func TestParallelDownloadUsesConfiguredConnections(t *testing.T) {
	payload := bytes.Repeat([]byte("parallel-package"), 1<<20)
	sum := sha256.Sum256(payload)
	var requests atomic.Int32
	started := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, end := 0, len(payload)-1
		if value := r.Header.Get("Range"); value != "bytes=0-" {
			if count, err := fmt.Sscanf(value, "bytes=%d-%d", &start, &end); err != nil || count != 2 || start < 0 || end < start || end >= len(payload) {
				t.Errorf("unexpected download range %q", value)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		w.Header().Set("ETag", `"parallel-v1"`)
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.Header().Set("Content-Length", fmt.Sprint(end-start+1))
		w.WriteHeader(http.StatusPartialContent)
		w.(http.Flusher).Flush()
		// Hold all initial bodies until four requests arrive. A fixed sleep
		// counts canceled handlers unwinding while a worker starts a new range.
		if requests.Add(1) == 4 {
			close(started)
		}
		select {
		case <-started:
		case <-r.Context().Done():
			return
		}
		_, _ = w.Write(payload[start : end+1])
	}))
	defer server.Close()
	manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), nil)
	if manager.connections != max(1, runtime.NumCPU()/2) {
		t.Fatalf("connections=%d cores=%d", manager.connections, runtime.NumCPU())
	}
	status := manager.Status()
	if status.Connections != manager.connections || status.Total != fixtureRelease("fixture").Bytes {
		t.Fatalf("confirmation metadata=%+v", status)
	}
	manager.connections = 4
	manager.release.URL, manager.release.SHA256, manager.release.Bytes = server.URL, hex.EncodeToString(sum[:]), int64(len(payload))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := manager.download(ctx, manager.archivePath()); err != nil {
		t.Fatalf("download with four concurrent requests failed after %d arrivals: %v", requests.Load(), err)
	}
	if requests.Load() < 4 {
		t.Fatalf("concurrent requests=%d, want at least four", requests.Load())
	}
	data, err := os.ReadFile(manager.archivePath())
	if err != nil || !bytes.Equal(data, payload) {
		t.Fatalf("parallel result differs, err=%v", err)
	}
}
func TestResumeInterruptedDirectorySwitch(t *testing.T) {
	for _, candidate := range []string{"Browser", "previous", "incomplete"} {
		t.Run(candidate, func(t *testing.T) {
			dir := t.TempDir()
			live := filepath.Join(dir, "Browser")
			stage := filepath.Join(dir, ".install-fixture")
			m := fixtureManager(live, nil)
			if err := fixtureRuntime(filepath.Join(stage, "Browser"), fixtureRelease("invalid")); err != nil {
				t.Fatal(err)
			}
			if candidate != "incomplete" {
				if err := fixtureRuntime(filepath.Join(stage, candidate), m.release); err != nil {
					t.Fatal(err)
				}
			}
			if candidate == "incomplete" {
				if p := m.Status(); p.Phase != "missing" {
					t.Fatal("published invalid tree", p)
				}
				if _, err := os.Lstat(live); !os.IsNotExist(err) {
					t.Fatal("unexpected destination", err)
				}
				return
			}
			if p := m.Status(); p.Phase != "ready" {
				t.Fatal(p)
			}
			if err := m.release.Check(live); err != nil {
				t.Fatal(err)
			}
			version, err := os.ReadFile(filepath.Join(dir, "runtime.version"))
			if err != nil || string(version) != m.release.Version+"\n" {
				t.Fatal("version marker missing", err)
			}
			if p := New(live, m.release, nil).Status(); p.Phase != "ready" {
				t.Fatal("second start", p)
			}
		})
	}
}

func TestCandidateMustOpenTabBeforeReplacingWorkingRuntime(t *testing.T) {
	old, next := fixtureRelease("old"), fixtureRelease("new")
	live := filepath.Join(t.TempDir(), "Browser")
	if err := fixtureRuntime(live, old); err != nil {
		t.Fatal(err)
	}
	payload := []byte("candidate release")
	sum := sha256.Sum256(payload)
	next.Bytes, next.SHA256 = int64(len(payload)), hex.EncodeToString(sum[:])
	next.Extract = func(_ context.Context, _, dir string) error {
		return fixtureRuntime(filepath.Join(dir, "Browser"), next)
	}
	next.TestPrepared = func(ctx context.Context, candidate string) error {
		if candidate == live || old.Check(live) != nil || next.Check(candidate) != nil {
			t.Fatal("probe did not run against staged files beside working version")
		}
		return fmt.Errorf("window handshake failed")
	}
	m := New(live, next, nil)
	archive := m.archivePath()
	if err := os.MkdirAll(filepath.Dir(archive), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, payload, 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.install(context.Background()); err == nil || !strings.Contains(err.Error(), "window handshake failed") {
		t.Fatalf("failed trial: %v", err)
	}
	if err := old.Check(live); err != nil {
		t.Fatalf("previous runtime lost: %v", err)
	}
	m.release.TestPrepared = func(_ context.Context, dir string) error { return next.Check(dir) }
	if err := m.install(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := next.Check(live); err != nil {
		t.Fatal(err)
	}
}
