//go:build windows

// Package browsersession persists browser tabs left open at shutdown so the
// next browser launch can ask whether to restore them. The file is encrypted with the
// current Windows user's DPAPI key.
package browsersession

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

const schemaVersion = 2

var errNewerSchema = errors.New("browser session uses a newer format")

type Tab struct {
	TunnelID   string `json:"tunnelId"`
	TunnelName string `json:"tunnelName,omitempty"`
	SiteID     string `json:"siteId,omitempty"`
	SiteName   string `json:"siteName"`
	URL        string `json:"url"`
	KeepLogin  bool   `json:"keepLogin"`
}

type TunnelSession struct {
	Dirty     bool   `json:"dirty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
	Tabs      []Tab  `json:"tabs,omitempty"`
}

type State struct {
	Version   int                      `json:"version"`
	UpdatedAt string                   `json:"updatedAt,omitempty"`
	Sessions  map[string]TunnelSession `json:"sessions,omitempty"`
	// Legacy fields from schema v1 are read once and migrated into Sessions.
	Dirty bool  `json:"dirty,omitempty"`
	Tabs  []Tab `json:"tabs,omitempty"`
}

type Store struct {
	mu    sync.Mutex
	path  string
	state State
}

// Open reads an encrypted session file. A missing file yields an empty clean
// session. A corrupt or foreign-user file returns an error so callers can
// decide whether to ignore or preserve it.
func Open(path string) (*Store, error) {
	s, _, err := open(path, false)
	return s, err
}

// OpenForRun opens the session store after the application has acquired the
// data directory's single-instance lock. If the snapshot cannot be decoded,
// preserve its exact bytes before publishing a fresh store for this user.
func OpenForRun(path string) (*Store, string, error) {
	return open(path, true)
}

func open(path string, recoverUnreadable bool) (*Store, string, error) {
	s := &Store{path: path, state: State{Version: schemaVersion, Sessions: map[string]TunnelSession{}}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return s, "", nil
		}
		return nil, "", fmt.Errorf("read browser session: %w", err)
	}
	if err = s.load(raw); err == nil {
		return s, "", nil
	}
	if !recoverUnreadable || errors.Is(err, errNewerSchema) || errors.Is(err, os.ErrPermission) {
		return nil, "", err
	}
	digest := sha256.Sum256(raw)
	backup := fmt.Sprintf("%s.unreadable-%x.bak", path, digest[:8])
	if err := atomicfile.CreateOrVerify(backup, raw); err != nil {
		return nil, "", fmt.Errorf("back up unreadable browser session: %w", err)
	}
	if err := s.persistLocked(s.state); err != nil {
		return nil, backup, fmt.Errorf("start fresh browser session: %w", err)
	}
	return s, backup, nil
}

func (s *Store) load(raw []byte) error {
	plain, err := securestore.Unprotect(raw)
	if err != nil {
		return fmt.Errorf("decrypt browser session: %w", err)
	}
	defer clear(plain)
	// A newer version may redefine the types of fields besides version.
	var header *struct{ Version int }
	if err := json.Unmarshal(plain, &header); err != nil {
		return fmt.Errorf("parse browser session: %w", err)
	}
	if header == nil {
		return errors.New("parse browser session: expected an object")
	}
	if header.Version > schemaVersion {
		return fmt.Errorf("%w: %d", errNewerSchema, header.Version)
	}
	next := State{Version: schemaVersion}
	if err := json.Unmarshal(plain, &next); err != nil {
		return fmt.Errorf("parse browser session: %w", err)
	}
	if next.Sessions == nil {
		next.Sessions = map[string]TunnelSession{}
	}
	s.state = next
	if s.state.Version < schemaVersion {
		s.migrateLegacyLocked()
	}
	return nil
}

// migrateLegacyLocked converts the single global v1 session into per-tunnel
// sessions. Caller holds no lock during Open.
func (s *Store) migrateLegacyLocked() {
	for _, tab := range s.state.Tabs {
		if tab.TunnelID == "" {
			continue
		}
		session := s.state.Sessions[tab.TunnelID]
		session.Dirty = s.state.Dirty
		session.Tabs = append(session.Tabs, tab)
		s.state.Sessions[tab.TunnelID] = session
	}
	s.state.Tabs = nil
	s.state.Dirty = false
	s.state.Version = schemaVersion
}

// BeginRun is kept for the startup path. Per-tunnel dirty flags come from the
// last run; starting the app must not make a clean session dirty.
func (s *Store) BeginRun() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Version = schemaVersion
	if s.state.Sessions == nil {
		s.state.Sessions = map[string]TunnelSession{}
	}
	return nil
}

func (s *Store) Dirty(tunnelID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Sessions[tunnelID].Dirty
}

func (s *Store) Tabs(tunnelID string) []Tab {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Tab(nil), s.state.Sessions[tunnelID].Tabs...)
}

// AllTabs returns every tunnel's restorable tabs. It is used by tests and by
// diagnostic output.
func (s *Store) AllTabs() []Tab {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Tab
	for _, session := range s.state.Sessions {
		out = append(out, session.Tabs...)
	}
	return out
}

// SetTunnelTabs records the currently open tabs that are available to restore.
func (s *Store) SetTunnelTabs(tunnelID string, tabs []Tab) error {
	if tunnelID == "" {
		return fmt.Errorf("tunnel id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	copied := make([]Tab, 0, len(tabs))
	for _, tab := range tabs {
		tab.TunnelID = tunnelID
		copied = append(copied, tab)
	}
	session := s.state.Sessions[tunnelID]
	session.Dirty = true
	session.Tabs = copied
	return s.commitSession(tunnelID, session)
}

// RemoveTab removes one saved tab that was closed during restoration. Other
// saved tabs may still be loading or waiting to be opened.
func (s *Store) RemoveTab(tunnelID, siteID, name, url string, keepLogin bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.state.Sessions[tunnelID]
	index := slices.IndexFunc(session.Tabs, func(tab Tab) bool {
		return tab.SiteID == siteID && tab.SiteName == name && tab.URL == url && tab.KeepLogin == keepLogin
	})
	if index < 0 {
		return nil
	}
	session.Tabs = slices.Delete(slices.Clone(session.Tabs), index, index+1)
	return s.commitSession(tunnelID, session)
}

// RemoveTemporaryTabs removes stored private URLs without touching other browsers.
func (s *Store) RemoveTemporaryTabs(tunnelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.state.Sessions[tunnelID]
	isTemporary := func(t Tab) bool { return !t.KeepLogin }
	if !slices.ContainsFunc(session.Tabs, isTemporary) {
		return nil
	}
	session.Tabs = slices.DeleteFunc(slices.Clone(session.Tabs), isTemporary)
	return s.commitSession(tunnelID, session)
}

// ClearTunnel drops a tunnel's tabs and marks it clean.
func (s *Store) ClearTunnel(tunnelID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.state.Sessions[tunnelID]; !exists {
		return nil
	}
	return s.commitSession(tunnelID, TunnelSession{})
}

// MarkTunnelClean is a legacy alias for ClearTunnel.
func (s *Store) MarkTunnelClean(tunnelID string) error {
	return s.ClearTunnel(tunnelID)
}

// MarkClean clears every saved browser session.
func (s *Store) MarkClean() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistLocked(State{Version: schemaVersion, Sessions: map[string]TunnelSession{}})
}

// ClearTabs is a compatibility helper for the old global prompt. It clears all
// sessions and keeps the file valid.
func (s *Store) ClearTabs() error {
	return s.MarkClean()
}

// Called with the store lock held. The visible map changes only after publication.
func (s *Store) commitSession(id string, session TunnelSession) error {
	next := s.state
	next.Sessions = maps.Clone(s.state.Sessions)
	if len(session.Tabs) == 0 {
		delete(next.Sessions, id)
	} else {
		next.Sessions[id] = session
	}
	return s.persistLocked(next)
}
func (s *Store) persistLocked(next State) error {
	next.Version = schemaVersion
	next.UpdatedAt = time.Now().Format(time.RFC3339)
	plain, err := json.Marshal(next)
	if err != nil {
		return err
	}
	defer clear(plain)
	protected, err := securestore.Protect(plain)
	if err != nil {
		return err
	}
	if err = atomicfile.Write(s.path, protected); err != nil {
		return err
	}
	s.state = next
	return nil
}
