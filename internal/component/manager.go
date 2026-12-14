// Package component installs pinned, optional runtime distributions.
package component

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/cavaliergopher/grab/v3"
	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
)

type Package struct {
	Version, URL, SHA256           string
	Bytes                          int64
	ArchivePrefix, Extension, Root string
	Check                          func(directory string) error
	// Inspect describes a non-current installation. Permission to use an older
	// build requires verifying that build's full manifest.
	Inspect      func(directory string, checkErr error) (phase, installedVersion string, problem error)
	TestPrepared func(context.Context, string) error
	Extract      func(ctx context.Context, archive, stage string) error
}

type Progress struct {
	Connections      int    `json:"connections"`
	Resumed          bool   `json:"resumed"`
	Phase            string `json:"phase"`
	Version          string `json:"version"`
	InstalledVersion string `json:"installedVersion,omitempty"`
	Downloaded       int64  `json:"downloaded"`
	Total            int64  `json:"total"`
	Error            string `json:"error,omitempty"`
}

type Manager struct {
	directory   string
	connections int
	release     Package
	client      *grab.Client
	notify      func(Progress)
	mu          sync.Mutex
	cancel      context.CancelFunc
	done        chan struct{}
	state       Progress
}

func New(directory string, release Package, notify func(Progress)) *Manager {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 30 * time.Second
	client := grab.NewClient()
	client.HTTPClient = &http.Client{Transport: transport}
	return &Manager{directory: directory, connections: max(1, runtime.NumCPU()/2), release: release, client: client, notify: notify}
}

func (m *Manager) Status() Progress {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		return m.state
	}
	state := Progress{Phase: "ready", Version: m.release.Version, Total: m.release.Bytes, Connections: m.connections}
	err := m.checkInstalled()
	if err == nil {
		if m.release.Inspect != nil {
			state.InstalledVersion = m.release.Version
		}
		return state
	}
	if m.release.Inspect != nil {
		if _, statErr := os.Lstat(m.directory); os.IsNotExist(statErr) {
			state.Phase = "missing"
		} else {
			var problem error
			state.Phase, state.InstalledVersion, problem = m.release.Inspect(m.directory, err)
			if problem != nil {
				state.Error = problem.Error()
			}
		}
		return state
	}
	if m.state.Phase == "failed" || m.state.Phase == "cancelled" {
		return m.state
	}
	if _, statErr := os.Stat(m.directory); os.IsNotExist(statErr) {
		state.Phase = "missing"
	} else {
		state.Phase, state.Error = "failed", err.Error()
	}
	return state
}

// Start shares one preparation task between concurrent consumers.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.emitLocked()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	done := make(chan struct{})
	m.done = done
	m.state = Progress{Phase: "checking", Version: m.release.Version, Total: m.release.Bytes, Connections: m.connections}
	m.emitLocked()
	go func() {
		defer close(done)
		err := m.install(ctx)
		// A cancellation during the final atomic switch cannot undo a published
		// installation. Report success once install has committed it.
		if err != nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		cancel()
		m.cancel = nil
		switch {
		case errors.Is(err, context.Canceled):
			m.state.Phase = "cancelled"
		case err != nil:
			m.state.Phase, m.state.Error = "failed", err.Error()
		default:
			m.state.Phase, m.state.Error = "ready", ""
			if m.release.Inspect != nil {
				m.state.InstalledVersion = m.release.Version
			}
		}
		m.emitLocked()
	}()
}

func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel == nil {
		// A late cancellation from the UI still needs an acknowledgement.
		if m.state.Phase != "ready" {
			m.state = Progress{Phase: "cancelled", Version: m.release.Version, Total: m.release.Bytes, Connections: m.connections}
		}
		m.emitLocked()
		return
	}
	m.cancel()
	m.state.Phase = "cancelling"
	m.emitLocked()
}

// Close waits for the downloader to save its segment state before app exit.
func (m *Manager) Close() {
	m.mu.Lock()
	done := m.done
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (m *Manager) emitLocked() {
	if m.notify != nil {
		m.notify(m.state)
	}
}

func (m *Manager) update(phase string, downloaded, total int64, resumed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Cancellation keeps its status while the HTTP request or extractor exits.
	if m.state.Phase == "cancelling" || (m.state.Phase == "verifying" && phase == "downloading") {
		return
	}
	m.state.Phase, m.state.Downloaded, m.state.Total, m.state.Resumed = phase, downloaded, total, resumed
	m.emitLocked()
}

// If a previous process stopped between the two directory renames, finish
// publishing only a directory which passes the current release manifest.
func (m *Manager) checkInstalled() error {
	err := m.release.Check(m.directory)
	if err == nil {
		return nil
	}
	if _, stat := os.Lstat(m.directory); !os.IsNotExist(stat) {
		return err
	}
	parent := filepath.Dir(m.directory)
	stages, _ := os.ReadDir(parent)
	for _, stage := range stages {
		if !stage.IsDir() || !strings.HasPrefix(stage.Name(), ".install-") {
			continue
		}
		for _, name := range []string{m.release.Root, "previous"} {
			candidate := filepath.Join(parent, stage.Name(), name)
			if name == m.release.Root && m.release.TestPrepared != nil {
				stamp, err := os.ReadFile(filepath.Join(parent, stage.Name(), "tested"))
				if err != nil || string(stamp) != m.release.Version {
					continue
				}
			}
			info, statErr := os.Lstat(candidate)
			if statErr != nil || !info.IsDir() {
				continue
			}
			version := m.release.Version
			if candidateErr := m.release.Check(candidate); candidateErr != nil {
				if name != "previous" || m.release.Inspect == nil {
					continue
				}
				phase, installed, _ := m.release.Inspect(candidate, candidateErr)
				if phase != "update-available" {
					continue
				}
				version = installed
			}
			if e := atomicfile.MoveDir(candidate, m.directory); e != nil {
				return e
			}
			if err := m.recordVersion(version); err != nil {
				return err
			}
			return m.release.Check(m.directory)
		}
	}
	return err
}
func (m *Manager) install(ctx context.Context) error {
	if m.checkInstalled() == nil {
		return ctx.Err()
	}
	parent := filepath.Dir(m.directory)
	if err := os.MkdirAll(parent, 0755); err != nil {
		return fmt.Errorf("创建组件目录失败：%w", err)
	}
	archive := m.archivePath()
	if err := m.download(ctx, archive); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	stage, err := os.MkdirTemp(parent, ".install-")
	if err != nil {
		return fmt.Errorf("创建组件临时目录失败：%w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stage)
		}
	}()
	m.setPhase("extracting")
	if err := m.release.Extract(ctx, archive, stage); err != nil {
		return err
	}
	prepared := filepath.Join(stage, m.release.Root)
	if err := m.release.Check(prepared); err != nil {
		return fmt.Errorf("解包后的组件不完整：%w", err)
	}
	if m.release.TestPrepared != nil {
		m.setPhase("testing")
		if err := m.release.TestPrepared(ctx, prepared); err != nil {
			return fmt.Errorf("新版浏览器试开标签失败，尚未替换当前内核：%w", err)
		}
		if err := atomicfile.Write(filepath.Join(stage, "tested"), []byte(m.release.Version)); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.setPhase("installing")
	previous := filepath.Join(stage, "previous")
	_, existingErr := os.Stat(m.directory)
	if existingErr != nil && !os.IsNotExist(existingErr) {
		return fmt.Errorf("读取原组件目录失败：%w", existingErr)
	}
	if existingErr == nil {
		if err := atomicfile.MoveDir(m.directory, previous); err != nil {
			return fmt.Errorf("替换组件失败，请关闭正在使用该组件的连接后重试：%w", err)
		}
	}
	if err := atomicfile.MoveDir(prepared, m.directory); err != nil {
		if existingErr == nil {
			if restoreErr := atomicfile.MoveDir(previous, m.directory); restoreErr != nil {
				cleanup = false
				return fmt.Errorf("安装失败，原组件保留在 %s：%w", previous, errors.Join(err, restoreErr))
			}
		}
		return fmt.Errorf("安装组件失败：%w", err)
	}
	if err := m.recordVersion(m.release.Version); err != nil {
		return err
	}
	_ = os.Remove(archive)
	return nil
}

func (m *Manager) recordVersion(version string) error {
	if err := atomicfile.Write(filepath.Join(filepath.Dir(m.directory), "runtime.version"), []byte(version+"\n")); err != nil {
		return fmt.Errorf("记录组件版本失败：%w", err)
	}
	return nil
}

func (m *Manager) setPhase(phase string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state.Phase == "cancelling" {
		return
	}
	m.state.Phase = phase
	m.emitLocked()
}
