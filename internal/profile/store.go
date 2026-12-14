package profile

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
	"golang.org/x/crypto/pbkdf2"
)

const schemaVersion = 3

// ErrPortableVault means the file is a portable password-encrypted envelope
// and must be opened with OpenPortable instead of Open.
var ErrPortableVault = errors.New("profile store is a portable password vault")

type Forward struct {
	LocalPort  int    `json:"localPort"`
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
}

type ChainHop struct {
	Type     string `json:"type"` // socks5 | tunnel
	TunnelID string `json:"tunnelId,omitempty"`
	Host     string `json:"host,omitempty"`
	Port     int    `json:"port,omitempty"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type Site struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	TunnelID  string `json:"tunnelId"`
	BrowserID string `json:"browserId,omitempty"`
	URL       string `json:"url"`
	KeepLogin bool   `json:"keepLogin"`
	LoginMode string `json:"loginMode,omitempty"` // inherit | persist | ephemeral
	// AllowAutofill is retained for backward compatibility with the old
	// password vault. The current UI no longer reads or changes it, but an
	// older build must still see the saved choice after a downgrade.
	AllowAutofill      bool     `json:"allowAutofill,omitempty"`
	AllowHosts         []string `json:"allowHosts,omitempty"`
	AllowedPermissions []string `json:"allowedPermissions,omitempty"`
	AllowWebRTC        bool     `json:"allowWebRTC,omitempty"`
}

// SiteBrowserID returns the effective browser identity for a site. New sites
// prefer BrowserID; legacy sites fall back to TunnelID.
func SiteBrowserID(site Site) string {
	if site.BrowserID != "" {
		return site.BrowserID
	}
	return site.TunnelID
}

type Credential struct {
	ID       string `json:"id"`
	Site     string `json:"site"`
	Username string `json:"username"`
	Password string `json:"password"`
	LastUsed string `json:"lastUsed,omitempty"`
}

// SavedProxy is a reusable SOCKS5 entry-chain hop. Passwords live only inside
// the encrypted profile store and are never returned to the UI list.
type SavedProxy struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
}

type VaultSecurity struct {
	MasterPassword bool   `json:"masterPassword,omitempty"`
	Salt           string `json:"salt,omitempty"`
	Verifier       string `json:"verifier,omitempty"`
}

// WindowPlacement remembers a tunnel browser's restored window rectangle.
type WindowPlacement struct {
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	Width     int32 `json:"width"`
	Height    int32 `json:"height"`
	Maximized bool  `json:"maximized,omitempty"`
}

type Profile struct {
	ID                     string     `json:"id"`
	Name                   string     `json:"name"`
	Host                   string     `json:"host"`
	Port                   int        `json:"port"`
	User                   string     `json:"user"`
	AuthType               string     `json:"authType"`
	Password               string     `json:"password,omitempty"`
	KeyPath                string     `json:"keyPath,omitempty"`
	KeyPassphrase          string     `json:"keyPassphrase,omitempty"`
	AutoConnectOnNextStart bool       `json:"autoConnectOnNextStart,omitempty"`
	Forwards               []Forward  `json:"forwards,omitempty"`
	Chain                  []ChainHop `json:"chain,omitempty"`
}

type Settings struct {
	AutoConnectOnLaunch bool `json:"autoConnectOnLaunch"`
	LaunchAtLogin       bool `json:"launchAtLogin"`
	DefaultKeepLogin    bool `json:"defaultKeepLogin"`
	DefaultKeepLoginSet bool `json:"defaultKeepLoginSet,omitempty"`
	CloseToTray         bool `json:"closeToTray"`
	CloseToTraySet      bool `json:"closeToTraySet,omitempty"`
	// KeepAliveSeconds is 0 for disabled; KeepAliveSet distinguishes a stored
	// disabled value from an older file that never had this setting.
	KeepAliveSeconds int    `json:"keepAliveSeconds,omitempty"`
	KeepAliveSet     bool   `json:"keepAliveSet,omitempty"`
	Theme            string `json:"theme,omitempty"` // system | light | dark
	Configured       bool   `json:"configured,omitempty"`
}

// EffectiveTheme returns a valid theme preference for older stores.
func (s Settings) EffectiveTheme() string {
	switch s.Theme {
	case "light", "dark":
		return s.Theme
	default:
		return "system"
	}
}

// EffectiveKeepAliveSeconds returns the stored value or the legacy default.
func (s Settings) EffectiveKeepAliveSeconds() int {
	if s.KeepAliveSet {
		return s.KeepAliveSeconds
	}
	return 30
}

type State struct {
	Version      int               `json:"version"`
	Profiles     []Profile         `json:"profiles"`
	Sites        []Site            `json:"sites,omitempty"`
	Credentials  []Credential      `json:"credentials,omitempty"`
	SavedProxies []SavedProxy      `json:"savedProxies,omitempty"`
	LocalSSHKeys map[string]string `json:"localSSHKeys,omitempty"` // File paths and local aliases only.
	Vault        VaultSecurity     `json:"vault,omitempty"`
	Settings     Settings          `json:"settings,omitempty"`
	KnownHosts   map[string]string `json:"knownHosts,omitempty"` // host:port -> base64 public key
	// TunnelWhitelists is keyed by Browser.ID after schema v3. Legacy keys are
	// the old tunnel IDs, which are the migrated Browser IDs.
	TunnelWhitelists map[string][]string `json:"tunnelWhitelists,omitempty"`
	// TunnelWindows stores each browser's last normal window rectangle, keyed
	// by Browser.ID.
	TunnelWindows map[string]WindowPlacement `json:"tunnelWindows,omitempty"`

	Servers      []route.Server      `json:"servers,omitempty"`
	Proxies      []route.Proxy       `json:"proxies,omitempty"`
	Routes       []route.Route       `json:"routes,omitempty"`
	ForwardRules []route.ForwardRule `json:"forwardRules,omitempty"`
	Browsers     []route.Browser     `json:"browsers,omitempty"`

	// Session snapshots live in a separate file. Keep deletions until it has been updated.
	DeletedBrowserSessions []string `json:"deletedBrowserSessions,omitempty"`

	// RouteSchema is the route-entity migration marker. Old builds do not
	// know this field and drop it when saving, so an old-build downgrade makes
	// the next launch migrate again from the legacy fields.
	RouteSchema int `json:"routeSchema,omitempty"`
}

type Store struct {
	mu            sync.Mutex
	path          string
	state         State
	portable      *portablevault.Session
	upgradeSource []byte // Encrypted original retained while a pre-upgrade backup is unwritable.
}

func Open(path string) (*Store, error) {
	s := &Store{path: path, state: State{Version: schemaVersion, KnownHosts: map[string]string{}}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// A brand-new store has no legacy profiles to migrate. Mark route
			// schema as current so an empty first launch does not create a
			// backup or attempt migration.
			s.state.RouteSchema = routeSchemaVersion
			return s, nil
		}
		return nil, fmt.Errorf("read encrypted profiles: %w", err)
	}
	if portablevault.IsPortable(raw) {
		return nil, ErrPortableVault
	}
	plain, err := securestore.Unprotect(raw)
	if err != nil {
		return nil, fmt.Errorf("decrypt profiles: %w", err)
	}
	defer clear(plain)
	if err := json.Unmarshal(plain, &s.state); err != nil {
		return nil, fmt.Errorf("parse profiles: %w", err)
	}
	s.prepareUpgrade(raw)
	if s.state.KnownHosts == nil {
		s.state.KnownHosts = map[string]string{}
	}
	if s.state.TunnelWhitelists == nil {
		s.state.TunnelWhitelists = map[string][]string{}
	}
	return s, nil
}

func (s *Store) Path() string { return s.path }

// IsPortableFile reports whether path is a portable password-encrypted state
// file. It only reads the file magic and does not decrypt anything.
func IsPortableFile(path string) (bool, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	var header [portablevault.HeaderSize]byte
	if _, err = io.ReadFull(f, header[:]); err == io.EOF || err == io.ErrUnexpectedEOF {
		return false, nil
	} else if err != nil {
		return false, err
	}
	return portablevault.IsPortable(header[:]), nil
}

// OpenPortable opens a password-encrypted portable state file and keeps the
// data key in memory for subsequent commits.
func OpenPortable(path, password string) (*Store, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read portable profiles: %w", err)
	}
	session, plain, err := portablevault.OpenSession(raw, password)
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	state := State{Version: schemaVersion, KnownHosts: map[string]string{}}
	if err := json.Unmarshal(plain, &state); err != nil {
		session.Close()
		return nil, fmt.Errorf("parse profiles: %w", err)
	}

	if state.KnownHosts == nil {
		state.KnownHosts = map[string]string{}
	}
	if state.TunnelWhitelists == nil {
		state.TunnelWhitelists = map[string][]string{}
	}
	s := &Store{path: path, state: state, portable: session}
	s.prepareUpgrade(raw)
	return s, nil
}

// EnablePortable migrates the current DPAPI store to a portable password
// envelope. The old DPAPI file is copied to a backup before replacement.
func (s *Store) EnablePortable(password string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portable != nil {
		return "", fmt.Errorf("already in portable mode")
	}
	plain, err := json.Marshal(s.state)
	if err != nil {
		return "", fmt.Errorf("encode profiles: %w", err)
	}
	data, recovery, err := portablevault.Seal(plain, password, portablevault.DefaultParams())
	if err != nil {
		return "", err
	}
	if err := s.backupLocked(".pre-portable.bak"); err != nil {
		return "", err
	}
	if err := s.writeMain(data); err != nil {
		return "", err
	}
	session, _, err := portablevault.OpenSession(data, password)
	if err != nil {
		return "", err
	}
	s.portable = session
	return recovery, nil
}

// DisablePortable migrates back to the default DPAPI mode.
func (s *Store) DisablePortable() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portable == nil {
		return fmt.Errorf("not in portable mode")
	}
	plain, err := json.Marshal(s.state)
	if err != nil {
		return fmt.Errorf("encode profiles: %w", err)
	}
	protected, err := securestore.Protect(plain)
	if err != nil {
		return fmt.Errorf("encrypt profiles: %w", err)
	}
	if err := s.backupLocked(".pre-dpapi.bak"); err != nil {
		return err
	}
	if err := s.writeMain(protected); err != nil {
		return err
	}
	s.portable.Close()
	s.portable = nil
	return nil
}

// ChangePortablePassword verifies the old password, rewraps the existing data
// key under a new password, and keeps the recovery key valid.
func (s *Store) ChangePortablePassword(oldPassword, newPassword string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portable == nil {
		return fmt.Errorf("not in portable mode")
	}
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("read portable profiles: %w", err)
	}
	check, plain, err := portablevault.OpenSession(raw, oldPassword)
	if err != nil {
		return err
	}
	clear(plain)
	defer check.Close()
	data, next, err := check.Rewrap(newPassword)
	if err != nil {
		return err
	}
	if err := atomicfile.Write(s.path+".pre-password-change.bak", raw); err != nil {
		next.Close()
		return err
	}
	if err := s.writeMain(data); err != nil {
		next.Close()
		return err
	}
	s.portable.Close()
	s.portable = next
	return nil
}

// Close wipes the in-memory portable data key.
func (s *Store) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.portable != nil {
		s.portable.Close()
		s.portable = nil
	}
}

// PortableMode reports whether the current session uses a portable
// password-encrypted file.
func (s *Store) PortableMode() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.portable != nil
}

// RecoverPortable rewrites a portable file using the recovery key and a new
// password, then returns the new recovery key. It is intended for the
// "forgot password" startup flow.
func RecoverPortable(path, recoveryKey, newPassword string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read portable profiles: %w", err)
	}
	plain, err := portablevault.OpenWithRecovery(raw, recoveryKey)
	if err != nil {
		return "", err
	}
	defer clear(plain)
	var state State
	if err := json.Unmarshal(plain, &state); err != nil {
		return "", fmt.Errorf("parse recovered profiles: %w", err)
	}
	data, newRecovery, err := portablevault.Seal(plain, newPassword, portablevault.DefaultParams())
	if err != nil {
		return "", err
	}
	if err := atomicfile.Write(path+".pre-recovery.bak", raw); err != nil {
		return "", err
	}
	if err := atomicfile.Write(path, data); err != nil {
		return "", err
	}
	return newRecovery, nil
}

func writeBackup(path, suffix string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read backup source: %w", err)
	}
	if err := atomicfile.Write(path+suffix, raw); err != nil {
		return fmt.Errorf("write backup: %w", err)
	}
	return nil
}

// A read-only directory can still be opened. Preserve the original before
// allowing any later edit to replace it.
func (s *Store) prepareUpgrade(original []byte) {
	if s.state.Version >= schemaVersion {
		return
	}
	s.state.Version = schemaVersion
	s.upgradeSource = original
	_ = s.preserveUpgrade()
}

func (s *Store) preserveUpgrade() error {
	if s.upgradeSource == nil {
		return nil
	}
	if err := preserveSnapshot(s.path+".pre-upgrade.bak", s.upgradeSource); err != nil {
		return err
	}
	s.upgradeSource = nil
	return nil
}

func (s *Store) backupLocked(suffix string) error {
	return writeBackup(s.path, suffix)
}

func (s *Store) Profiles() []Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Profile, len(s.state.Profiles))
	for i, p := range s.state.Profiles {
		out[i] = cloneProfile(p)
	}
	return out
}

func (s *Store) Put(p Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p = cloneProfile(p)
	next := cloneState(s.state)
	found := false
	for i := range next.Profiles {
		if next.Profiles[i].ID == p.ID {
			next.Profiles[i] = p
			found = true
			break
		}
	}
	if !found {
		next.Profiles = append(next.Profiles, p)
	}
	return s.commitLocked(next)
}

func (s *Store) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Profiles[:0]
	for _, p := range next.Profiles {
		if p.ID != id {
			filtered = append(filtered, p)
		}
	}
	next.Profiles = filtered
	return s.commitLocked(next)
}

func (s *Store) Sites() []Site {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Site, len(s.state.Sites))
	for i, site := range s.state.Sites {
		out[i] = cloneSite(site)
	}
	return out
}

func (s *Store) PutSite(site Site) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	site = cloneSite(site)
	next := cloneState(s.state)
	found := false
	for i := range next.Sites {
		if next.Sites[i].ID == site.ID {
			next.Sites[i] = site
			found = true
			break
		}
	}
	if !found {
		next.Sites = append(next.Sites, site)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteSite(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Sites[:0]
	for _, site := range next.Sites {
		if site.ID != id {
			filtered = append(filtered, site)
		}
	}
	next.Sites = filtered
	return s.commitLocked(next)
}

// TunnelWhitelist is kept for legacy callers; new code should use
// BrowserWhitelist.
func (s *Store) TunnelWhitelist(tunnelID string) []string {
	return s.BrowserWhitelist(tunnelID)
}

// BrowserWhitelist returns the effective whitelist for one browser. Legacy
// per-site entries are merged so pre-M27 profiles keep working. Sites use
// SiteBrowserID so both tunnelId-only and browserId-only rows are included.
func (s *Store) BrowserWhitelist(browserID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.browserWhitelistLocked(browserID)
}

func (s *Store) browserWhitelistLocked(browserID string) []string {
	if browserID == "" {
		return nil
	}
	out := append([]string(nil), s.state.TunnelWhitelists[browserID]...)
	for _, site := range s.state.Sites {
		if SiteBrowserID(site) == browserID {
			out = append(out, site.AllowHosts...)
		}
	}
	return out
}

// BrowserWhitelists collects the effective lists in a single pass, including
// legacy site rules. Return owned slices just like BrowserWhitelist.
func (s *Store) BrowserWhitelists() map[string][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string][]string, len(s.state.Browsers))
	for _, browser := range s.state.Browsers {
		out[browser.ID] = slices.Clone(s.state.TunnelWhitelists[browser.ID])
	}
	for _, site := range s.state.Sites {
		id := SiteBrowserID(site)
		if _, exists := out[id]; exists && id != "" && len(site.AllowHosts) != 0 {
			out[id] = append(out[id], site.AllowHosts...)
		}
	}
	return out
}

// SetTunnelWhitelist is kept for legacy callers; new code should use
// SetBrowserWhitelist.
func (s *Store) SetTunnelWhitelist(tunnelID string, hosts []string) error {
	return s.SetBrowserWhitelist(tunnelID, hosts)
}

// SetBrowserWhitelist replaces the whitelist for one browser. Legacy per-site
// entries for the same effective browser are cleared because the browser-level
// list is now authoritative.
func (s *Store) SetBrowserWhitelist(browserID string, hosts []string) error {
	if browserID == "" {
		return fmt.Errorf("browser id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if next.TunnelWhitelists == nil {
		next.TunnelWhitelists = map[string][]string{}
	}
	if len(hosts) == 0 {
		delete(next.TunnelWhitelists, browserID)
	} else {
		next.TunnelWhitelists[browserID] = append([]string(nil), hosts...)
	}
	for i := range next.Sites {
		if SiteBrowserID(next.Sites[i]) == browserID {
			next.Sites[i].AllowHosts = nil
		}
	}
	return s.commitLocked(next)
}

func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Settings
}

func (s *Store) PutSettings(settings Settings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	next.Settings = settings
	return s.commitLocked(next)
}

func (s *Store) SetProfileAutoConnect(id string, value bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	for i := range next.Profiles {
		if next.Profiles[i].ID == id {
			next.Profiles[i].AutoConnectOnNextStart = value
			return s.commitLocked(next)
		}
	}
	return fmt.Errorf("profile %s not found", id)
}

func (s *Store) VaultSecurity() VaultSecurity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state.Vault
}

// SetMasterPassword stores a PBKDF2 verifier inside the DPAPI-encrypted
// state. It gates vault unlock; it is not the at-rest encryption key.
func (s *Store) SetMasterPassword(password string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if password == "" {
		next.Vault = VaultSecurity{}
		return s.commitLocked(next)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	key := pbkdf2.Key([]byte(password), salt, 210000, 32, sha256.New)
	next.Vault = VaultSecurity{
		MasterPassword: true,
		Salt:           base64.StdEncoding.EncodeToString(salt),
		Verifier:       base64.StdEncoding.EncodeToString(key),
	}
	return s.commitLocked(next)
}

func (s *Store) VerifyMasterPassword(password string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	security := s.state.Vault
	if !security.MasterPassword {
		return true
	}
	salt, err := base64.StdEncoding.DecodeString(security.Salt)
	if err != nil {
		return false
	}
	expected, err := base64.StdEncoding.DecodeString(security.Verifier)
	if err != nil {
		return false
	}
	actual := pbkdf2.Key([]byte(password), salt, 210000, len(expected), sha256.New)
	return subtle.ConstantTimeCompare(actual, expected) == 1
}

func (s *Store) Credentials() []Credential {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Credential, len(s.state.Credentials))
	copy(out, s.state.Credentials)
	return out
}

func (s *Store) PutCredential(credential Credential) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.Credentials {
		if next.Credentials[i].ID == credential.ID {
			next.Credentials[i] = credential
			found = true
			break
		}
	}
	if !found {
		next.Credentials = append(next.Credentials, credential)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteCredential(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Credentials[:0]
	for _, credential := range next.Credentials {
		if credential.ID != id {
			filtered = append(filtered, credential)
		}
	}
	next.Credentials = filtered
	return s.commitLocked(next)
}

// TunnelWindowPlacement returns the saved normal window rectangle for one
// tunnel browser.
func (s *Store) TunnelWindowPlacement(tunnelID string) (WindowPlacement, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if tunnelID == "" {
		return WindowPlacement{}, false
	}
	placement, ok := s.state.TunnelWindows[tunnelID]
	return placement, ok
}

func (s *Store) SetTunnelWindowPlacement(tunnelID string, placement WindowPlacement) error {
	if tunnelID == "" {
		return fmt.Errorf("tunnel id is required")
	}
	if placement.Width < 320 || placement.Height < 240 {
		return fmt.Errorf("window placement is too small")
	}
	if placement.Width > 20000 || placement.Height > 20000 {
		return fmt.Errorf("window placement is too large")
	}
	if placement.X < -100000 || placement.X > 100000 || placement.Y < -100000 || placement.Y > 100000 {
		return fmt.Errorf("window placement is out of range")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if next.TunnelWindows == nil {
		next.TunnelWindows = map[string]WindowPlacement{}
	}
	next.TunnelWindows[tunnelID] = placement
	return s.commitLocked(next)
}

func (s *Store) SavedProxies() []SavedProxy {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]SavedProxy, len(s.state.SavedProxies))
	copy(out, s.state.SavedProxies)
	return out
}

func (s *Store) PutSavedProxy(proxy SavedProxy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.SavedProxies {
		if next.SavedProxies[i].ID == proxy.ID {
			next.SavedProxies[i] = proxy
			found = true
			break
		}
	}
	if !found {
		next.SavedProxies = append(next.SavedProxies, proxy)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteSavedProxy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.SavedProxies[:0]
	for _, proxy := range next.SavedProxies {
		if proxy.ID != id {
			filtered = append(filtered, proxy)
		}
	}
	next.SavedProxies = filtered
	return s.commitLocked(next)
}

func (s *Store) Servers() []route.Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]route.Server, len(s.state.Servers))
	for i, server := range s.state.Servers {
		out[i] = cloneServer(server)
	}
	return out
}

func (s *Store) PutServer(server route.Server) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.Servers {
		if next.Servers[i].ID == server.ID {
			next.Servers[i] = server
			found = true
			break
		}
	}
	if !found {
		next.Servers = append(next.Servers, server)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteServer(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Servers[:0]
	for _, server := range next.Servers {
		if server.ID != id {
			filtered = append(filtered, server)
		}
	}
	next.Servers = filtered
	return s.commitLocked(next)
}

func (s *Store) Proxies() []route.Proxy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]route.Proxy(nil), s.state.Proxies...)
}

func (s *Store) PutProxy(proxy route.Proxy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.Proxies {
		if next.Proxies[i].ID == proxy.ID {
			next.Proxies[i] = proxy
			found = true
			break
		}
	}
	if !found {
		next.Proxies = append(next.Proxies, proxy)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteProxy(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Proxies[:0]
	for _, proxy := range next.Proxies {
		if proxy.ID != id {
			filtered = append(filtered, proxy)
		}
	}
	next.Proxies = filtered
	return s.commitLocked(next)
}

func (s *Store) Routes() []route.Route {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]route.Route, len(s.state.Routes))
	for i, r := range s.state.Routes {
		out[i] = cloneRoute(r)
	}
	return out
}

func (s *Store) PutRoute(r route.Route) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r = cloneRoute(r)
	next := cloneState(s.state)
	found := false
	for i := range next.Routes {
		if next.Routes[i].ID == r.ID {
			next.Routes[i] = r
			found = true
			break
		}
	}
	if !found {
		next.Routes = append(next.Routes, r)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteRoute(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.Routes[:0]
	for _, r := range next.Routes {
		if r.ID != id {
			filtered = append(filtered, r)
		}
	}
	next.Routes = filtered
	return s.commitLocked(next)
}

func (s *Store) ForwardRules() []route.ForwardRule {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]route.ForwardRule(nil), s.state.ForwardRules...)
}

func (s *Store) PutForwardRule(rule route.ForwardRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.ForwardRules {
		if next.ForwardRules[i].ID == rule.ID {
			next.ForwardRules[i] = rule
			found = true
			break
		}
	}
	if !found {
		next.ForwardRules = append(next.ForwardRules, rule)
	}
	return s.commitLocked(next)
}

func (s *Store) DeleteForwardRule(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	filtered := next.ForwardRules[:0]
	for _, rule := range next.ForwardRules {
		if rule.ID != id {
			filtered = append(filtered, rule)
		}
	}
	next.ForwardRules = filtered
	return s.commitLocked(next)
}

func (s *Store) Browsers() []route.Browser {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]route.Browser(nil), s.state.Browsers...)
}

func (s *Store) PutBrowser(browser route.Browser) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	found := false
	for i := range next.Browsers {
		if next.Browsers[i].ID == browser.ID {
			next.Browsers[i] = browser
			found = true
			break
		}
	}
	if !found {
		next.Browsers = append(next.Browsers, browser)
	}
	next.DeletedBrowserSessions = slices.DeleteFunc(next.DeletedBrowserSessions, func(id string) bool { return id == browser.ID })
	return s.commitLocked(next)
}

func (s *Store) DeleteBrowser(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	next.Browsers = slices.DeleteFunc(next.Browsers, func(b route.Browser) bool { return b.ID == id })
	next.Sites = slices.DeleteFunc(next.Sites, func(site Site) bool { return SiteBrowserID(site) == id })
	delete(next.TunnelWhitelists, id)
	delete(next.TunnelWindows, id)
	if !slices.Contains(next.DeletedBrowserSessions, id) {
		next.DeletedBrowserSessions = append(next.DeletedBrowserSessions, id)
	}
	return s.commitLocked(next)
}

// Retry only deletions explicitly committed in this configuration. An older
// or restored configuration can legitimately omit other browsers' snapshots.
func (s *Store) ClearDeletedBrowserSessions(clearTabs func(string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.state.DeletedBrowserSessions) == 0 {
		return nil
	}
	next := s.state
	next.DeletedBrowserSessions = nil
	var cleanupErr error
	for _, id := range s.state.DeletedBrowserSessions {
		if err := clearTabs(id); err != nil {
			next.DeletedBrowserSessions = append(next.DeletedBrowserSessions, id)
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if len(next.DeletedBrowserSessions) == len(s.state.DeletedBrowserSessions) {
		return cleanupErr
	}
	return errors.Join(cleanupErr, s.commitLocked(next))
}

func (s *Store) BrowserWindowPlacement(browserID string) (WindowPlacement, bool) {
	return s.TunnelWindowPlacement(browserID)
}

func (s *Store) SetBrowserWindowPlacement(browserID string, placement WindowPlacement) error {
	return s.SetTunnelWindowPlacement(browserID, placement)
}

// Flush persists the current in-memory state. It is used after a schema
// migration so the marker and migrated entities survive a crash even when the
// user makes no edits.
func (s *Store) Flush() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.persistStateLocked(s.state)
}

func (s *Store) KnownHost(host string) ([]byte, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	encoded, ok := s.state.KnownHosts[host]
	if !ok {
		return nil, false
	}
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, false
	}
	return key, true
}

func (s *Store) SetKnownHost(host string, key []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	next.KnownHosts[host] = base64.StdEncoding.EncodeToString(key)
	return s.commitLocked(next)
}

func (s *Store) DeleteKnownHost(host string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	delete(next.KnownHosts, host)
	return s.commitLocked(next)
}

func (s *Store) commitLocked(next State) error {
	if err := s.persistStateLocked(next); err != nil {
		return err
	}
	s.state = next
	return nil
}

func (s *Store) persistStateLocked(state State) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return fmt.Errorf("create profile directory: %w", err)
	}
	plain, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("encode profiles: %w", err)
	}
	defer clear(plain)
	var data []byte
	if s.portable != nil {
		data, err = s.portable.Seal(plain)
	} else {
		data, err = securestore.Protect(plain)
	}
	if err != nil {
		return fmt.Errorf("encrypt profiles: %w", err)
	}
	return s.writeMain(data)
}

func (s *Store) writeMain(data []byte) error {
	if err := s.preserveUpgrade(); err != nil {
		return err
	}
	return atomicfile.Write(s.path, data)
}

func cloneState(in State) State {
	out := State{
		Version:      in.Version,
		Vault:        in.Vault,
		Settings:     in.Settings,
		RouteSchema:  in.RouteSchema,
		LocalSSHKeys: maps.Clone(in.LocalSSHKeys),
		KnownHosts:   make(map[string]string, len(in.KnownHosts)),
	}
	for k, v := range in.KnownHosts {
		out.KnownHosts[k] = v
	}
	out.Profiles = make([]Profile, len(in.Profiles))
	for i, p := range in.Profiles {
		out.Profiles[i] = cloneProfile(p)
	}
	out.Sites = make([]Site, len(in.Sites))
	for i, site := range in.Sites {
		out.Sites[i] = cloneSite(site)
	}
	out.Credentials = append([]Credential(nil), in.Credentials...)
	out.SavedProxies = append([]SavedProxy(nil), in.SavedProxies...)
	out.Servers = make([]route.Server, len(in.Servers))
	for i, server := range in.Servers {
		out.Servers[i] = cloneServer(server)
	}
	out.Proxies = append([]route.Proxy(nil), in.Proxies...)
	out.Routes = make([]route.Route, len(in.Routes))
	for i, r := range in.Routes {
		out.Routes[i] = cloneRoute(r)
	}
	out.ForwardRules = append([]route.ForwardRule(nil), in.ForwardRules...)
	out.DeletedBrowserSessions = slices.Clone(in.DeletedBrowserSessions)
	out.Browsers = append([]route.Browser(nil), in.Browsers...)
	if in.TunnelWhitelists != nil {
		out.TunnelWhitelists = make(map[string][]string, len(in.TunnelWhitelists))
		for k, v := range in.TunnelWhitelists {
			out.TunnelWhitelists[k] = append([]string(nil), v...)
		}
	}
	if in.TunnelWindows != nil {
		out.TunnelWindows = make(map[string]WindowPlacement, len(in.TunnelWindows))
		for k, v := range in.TunnelWindows {
			out.TunnelWindows[k] = v
		}
	}
	return out
}

func cloneProfile(p Profile) Profile {
	out := p
	out.Forwards = append([]Forward(nil), p.Forwards...)
	out.Chain = append([]ChainHop(nil), p.Chain...)
	return out
}

// cloneServer copies the optional AutoConnect value so a caller can never
// change the stored server through the pointer.
func cloneServer(server route.Server) route.Server {
	out := server
	if server.AutoConnect != nil {
		value := *server.AutoConnect
		out.AutoConnect = &value
	}
	return out
}

func cloneSite(site Site) Site {
	out := site
	out.AllowHosts = append([]string(nil), site.AllowHosts...)
	out.AllowedPermissions = append([]string(nil), site.AllowedPermissions...)
	return out
}

func cloneRoute(r route.Route) route.Route {
	out := r
	out.Hops = append([]route.RouteHop(nil), r.Hops...)
	return out
}
