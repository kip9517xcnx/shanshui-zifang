package profile

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func TestStoreRoundTripEncrypted(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	hostKey := []byte{1, 2, 3, 4, 5}
	if err := store.Put(Profile{
		ID: "p1", Name: "测试隧道", Host: "ssh.internal", Port: 22, User: "ops",
		AuthType: "password", Password: "plaintext-password",
		Forwards: []Forward{{LocalPort: 19001, RemoteHost: "web.internal", RemotePort: 80}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetKnownHost("ssh.internal:22", hostKey); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(Site{
		ID: "s1", Name: "内部系统", TunnelID: "p1", URL: "http://127.0.0.1:19001",
		KeepLogin: true, LoginMode: "inherit", AllowHosts: []string{"cdn.example.com"},
		AllowedPermissions: []string{"camera", "clipboard"}, AllowWebRTC: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutCredential(Credential{ID: "c1", Site: "内部系统", Username: "admin", Password: "credential-password"}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMasterPassword("master-password"); err != nil {
		t.Fatal(err)
	}
	if store.VerifyMasterPassword("wrong-password") {
		t.Fatal("wrong master password accepted")
	}
	if !store.VerifyMasterPassword("master-password") {
		t.Fatal("correct master password rejected")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range [][]byte{[]byte("plaintext-password"), []byte("测试隧道"), []byte("ssh.internal"), []byte("内部系统"), []byte("credential-password"), []byte("master-password")} {
		if bytes.Contains(raw, secret) {
			t.Fatalf("encrypted profile file contains plaintext %q", secret)
		}
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	credentials := reopened.Credentials()
	if len(credentials) != 1 || credentials[0].Password != "credential-password" {
		t.Fatalf("credentials = %+v", credentials)
	}
	if !reopened.VerifyMasterPassword("master-password") || reopened.VerifyMasterPassword("wrong") {
		t.Fatal("master password verifier did not survive round trip")
	}
	if err := reopened.SetProfileAutoConnect("p1", true); err != nil {
		t.Fatal(err)
	}
	if !reopened.Profiles()[0].AutoConnectOnNextStart {
		t.Fatal("auto-connect flag not set")
	}
	if err := reopened.SetProfileAutoConnect("p1", false); err != nil {
		t.Fatal(err)
	}
	if reopened.Profiles()[0].AutoConnectOnNextStart {
		t.Fatal("auto-connect flag not cleared")
	}
	if err := reopened.PutSettings(Settings{AutoConnectOnLaunch: true, LaunchAtLogin: true, DefaultKeepLogin: true, DefaultKeepLoginSet: true, CloseToTray: true, CloseToTraySet: true, Configured: true}); err != nil {
		t.Fatal(err)
	}
	if got := reopened.Settings(); !got.AutoConnectOnLaunch || !got.LaunchAtLogin || !got.DefaultKeepLogin || !got.DefaultKeepLoginSet || !got.CloseToTray || !got.CloseToTraySet || !got.Configured {
		t.Fatalf("settings = %+v", got)
	}
	sites := reopened.Sites()
	if len(sites) != 1 || sites[0].TunnelID != "p1" || !sites[0].KeepLogin {
		t.Fatalf("sites = %+v", sites)
	}
	if len(sites[0].AllowHosts) != 1 || sites[0].AllowHosts[0] != "cdn.example.com" ||
		len(sites[0].AllowedPermissions) != 2 || !sites[0].AllowWebRTC || sites[0].LoginMode != "inherit" {
		t.Fatalf("site browser policy = %+v", sites[0])
	}
	profiles := reopened.Profiles()
	if len(profiles) != 1 || profiles[0].Password != "plaintext-password" {
		t.Fatalf("profiles = %+v", profiles)
	}
	gotKey, ok := reopened.KnownHost("ssh.internal:22")
	if !ok || !bytes.Equal(gotKey, hostKey) {
		t.Fatalf("known host = %v, %v", gotKey, ok)
	}
}

func TestStoreRejectsCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	if err := os.WriteFile(path, []byte("not-dpapi"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("expected corrupt encrypted file to be rejected")
	}
}

func TestPortableModeMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Profile{ID: "p1", Name: "迁移测试", Host: "ssh.internal", Port: 22, User: "ops", AuthType: "password", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	recovery, err := store.EnablePortable("portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if recovery == "" {
		t.Fatal("missing recovery key")
	}
	portable, err := IsPortableFile(path)
	if err != nil || !portable {
		t.Fatalf("portable file = %v, err=%v", portable, err)
	}
	if _, err := Open(path); !errors.Is(err, ErrPortableVault) {
		t.Fatalf("Open portable error = %v", err)
	}
	if _, err := OpenPortable(path, "wrong-password"); err == nil {
		t.Fatal("wrong portable password accepted")
	}
	opened, err := OpenPortable(path, "portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened.Profiles()) != 1 || opened.Profiles()[0].ID != "p1" {
		t.Fatalf("portable profiles = %+v", opened.Profiles())
	}
	if err := opened.Put(Profile{ID: "p2", Name: "迁移后新增", Host: "ssh2.internal", Port: 22, User: "ops", AuthType: "password", Password: "secret2"}); err != nil {
		t.Fatal(err)
	}
	opened.Close()
	reopened, err := OpenPortable(path, "portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Profiles()) != 2 {
		t.Fatalf("portable commit lost data: %+v", reopened.Profiles())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := portablevault.OpenWithRecovery(raw, recovery)
	if err != nil {
		t.Fatal(err)
	}
	var recovered State
	if err := json.Unmarshal(plain, &recovered); err != nil {
		t.Fatal(err)
	}
	if len(recovered.Profiles) != 2 {
		t.Fatalf("recovery state profiles = %d", len(recovered.Profiles))
	}
	if err := reopened.DisablePortable(); err != nil {
		t.Fatal(err)
	}
	if portable, _ := IsPortableFile(path); portable {
		t.Fatal("file still portable after disable")
	}
	if _, err := os.Stat(path + ".pre-portable.bak"); err != nil {
		t.Fatalf("missing pre-portable backup: %v", err)
	}
	if _, err := os.Stat(path + ".pre-dpapi.bak"); err != nil {
		t.Fatalf("missing pre-dpapi backup: %v", err)
	}
	dpapiStore, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(dpapiStore.Profiles()) != 2 {
		t.Fatalf("DPAPI profiles after disable = %d", len(dpapiStore.Profiles()))
	}
}

func TestPortableRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Profile{ID: "p1", Name: "恢复测试", Host: "ssh.internal", Port: 22, User: "ops", AuthType: "password", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	recovery, err := store.EnablePortable("old-portable-password")
	if err != nil {
		t.Fatal(err)
	}
	newRecovery, err := RecoverPortable(path, recovery, "new-portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if newRecovery == "" || newRecovery == recovery {
		t.Fatalf("invalid new recovery key")
	}
	if _, err := OpenPortable(path, "old-portable-password"); err == nil {
		t.Fatal("old password still works after recovery")
	}
	recovered, err := OpenPortable(path, "new-portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(recovered.Profiles()) != 1 || recovered.Profiles()[0].ID != "p1" {
		t.Fatalf("recovered profiles = %+v", recovered.Profiles())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := portablevault.OpenWithRecovery(raw, recovery); err == nil {
		t.Fatal("old recovery key still works after recovery")
	}
	if _, err := portablevault.OpenWithRecovery(raw, newRecovery); err != nil {
		t.Fatalf("new recovery key does not work: %v", err)
	}
	if _, err := os.Stat(path + ".pre-recovery.bak"); err != nil {
		t.Fatalf("missing recovery backup: %v", err)
	}
}

func TestPortableBackupCanRestoreDPAPI(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Profile{ID: "p1", Name: "备份回滚", Host: "ssh.internal", Port: 22, User: "ops", AuthType: "password", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EnablePortable("portable-password"); err != nil {
		t.Fatal(err)
	}
	backup, err := os.ReadFile(path + ".pre-portable.bak")
	if err != nil {
		t.Fatal(err)
	}
	restorePath := filepath.Join(t.TempDir(), "restored.dpapi")
	if err := os.WriteFile(restorePath, backup, 0o600); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(restorePath)
	if err != nil {
		t.Fatalf("restored DPAPI backup cannot be opened: %v", err)
	}
	if len(restored.Profiles()) != 1 || restored.Profiles()[0].ID != "p1" {
		t.Fatalf("restored profiles = %+v", restored.Profiles())
	}
}

func TestChangePortablePasswordKeepsRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Put(Profile{ID: "p1", Name: "改密测试", Host: "ssh.internal", Port: 22, User: "ops", AuthType: "password", Password: "secret"}); err != nil {
		t.Fatal(err)
	}
	recovery, err := store.EnablePortable("old-portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ChangePortablePassword("wrong-old", "new-portable-password"); err == nil {
		t.Fatal("wrong old password accepted")
	}
	if err := store.ChangePortablePassword("old-portable-password", "new-portable-password"); err != nil {
		t.Fatal(err)
	}
	store.Close()
	if _, err := OpenPortable(path, "old-portable-password"); err == nil {
		t.Fatal("old password still works after change")
	}
	opened, err := OpenPortable(path, "new-portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(opened.Profiles()) != 1 {
		t.Fatalf("profiles after password change = %d", len(opened.Profiles()))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := portablevault.OpenWithRecovery(raw, recovery); err != nil {
		t.Fatalf("recovery key invalid after password change: %v", err)
	}
	if _, err := os.Stat(path + ".pre-password-change.bak"); err != nil {
		t.Fatalf("missing password-change backup: %v", err)
	}
}

func TestTunnelWhitelistMergesLegacyAndPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(Site{
		ID: "s1", Name: "a", TunnelID: "p1", URL: "http://127.0.0.1:19001",
		AllowHosts: []string{"legacy.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	got := store.TunnelWhitelist("p1")
	if len(got) != 1 || got[0] != "legacy.example.com" {
		t.Fatalf("legacy whitelist = %#v", got)
	}
	if err := store.SetTunnelWhitelist("p1", []string{"cdn.example.com", "192.168.1.5"}); err != nil {
		t.Fatal(err)
	}
	got = store.TunnelWhitelist("p1")
	if len(got) != 2 || got[0] != "cdn.example.com" || got[1] != "192.168.1.5" {
		t.Fatalf("tunnel whitelist = %#v", got)
	}
	for _, site := range store.Sites() {
		if len(site.AllowHosts) != 0 {
			t.Fatalf("legacy site whitelist was not cleared: %#v", site.AllowHosts)
		}
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got = reopened.TunnelWhitelist("p1")
	if len(got) != 2 || got[0] != "cdn.example.com" || got[1] != "192.168.1.5" {
		t.Fatalf("reopened whitelist = %#v", got)
	}
	if other := reopened.TunnelWhitelist("p2"); len(other) != 0 {
		t.Fatalf("other tunnel whitelist = %#v", other)
	}
}

func TestSavedProxyRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	proxy := SavedProxy{
		ID: "proxy-1", Name: "公司代理", Host: "127.0.0.1", Port: 1080,
		Username: "user", Password: "secret-pass",
	}
	if err := store.PutSavedProxy(proxy); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reopened.SavedProxies()
	if len(got) != 1 || got[0].ID != "proxy-1" || got[0].Password != "secret-pass" {
		t.Fatalf("saved proxies = %#v", got)
	}
	if err := reopened.DeleteSavedProxy("proxy-1"); err != nil {
		t.Fatal(err)
	}
	if left := reopened.SavedProxies(); len(left) != 0 {
		t.Fatalf("saved proxies after delete = %#v", left)
	}
}

func TestStoreWindowPlacementPersists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	want := WindowPlacement{X: -40, Y: 120, Width: 1280, Height: 900, Maximized: true}
	if err := store.SetTunnelWindowPlacement("t1", want); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := reopened.TunnelWindowPlacement("t1")
	if !ok || got != want {
		t.Fatalf("window placement = %+v ok=%v, want %+v", got, ok, want)
	}
	if _, ok := reopened.TunnelWindowPlacement("missing"); ok {
		t.Fatal("missing tunnel returned a placement")
	}
	if err := reopened.SetTunnelWindowPlacement("t1", WindowPlacement{Width: 10, Height: 10}); err == nil {
		t.Fatal("invalid small placement was accepted")
	}
}

func TestOpenLegacyStoreKeepsFieldsAndCreatesUpgradeBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	legacy := State{
		Version: 1,
		Profiles: []Profile{{
			ID: "t1", Name: "旧隧道", Host: "ssh.example.com", Port: 22, User: "ops",
			AuthType: "password", Password: "secret",
			Forwards: []Forward{{LocalPort: 18080, RemoteHost: "web.internal", RemotePort: 80}},
			Chain:    []ChainHop{{Type: "socks5", Host: "127.0.0.1", Port: 1080}},
		}},
		Sites: []Site{{
			ID: "s1", Name: "旧站点", TunnelID: "t1", URL: "https://example.com/",
			KeepLogin: true, LoginMode: "persist", AllowAutofill: true,
			AllowHosts:         []string{"cdn.example.com"},
			AllowedPermissions: []string{"camera"}, AllowWebRTC: true,
		}},
		Credentials:      []Credential{{ID: "c1", Site: "旧站点", Username: "alice", Password: "old"}},
		SavedProxies:     []SavedProxy{{ID: "p1", Name: "旧代理", Host: "127.0.0.1", Port: 1080}},
		Settings:         Settings{AutoConnectOnLaunch: true, DefaultKeepLogin: true, DefaultKeepLoginSet: true},
		KnownHosts:       map[string]string{"ssh.example.com:22": "a2V5"},
		TunnelWhitelists: map[string][]string{"t1": {"cdn.example.com"}},
		TunnelWindows:    map[string]WindowPlacement{"t1": {X: 10, Y: 20, Width: 1100, Height: 760}},
		Vault:            VaultSecurity{MasterPassword: true, Salt: "salt", Verifier: "verifier"},
	}
	plain, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	protected, err := securestore.Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, protected, 0o600); err != nil {
		t.Fatal(err)
	}

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if store.state.Version != schemaVersion {
		t.Fatalf("version = %d", store.state.Version)
	}
	sites := store.Sites()
	if len(sites) != 1 || !sites[0].AllowAutofill || sites[0].LoginMode != "persist" {
		t.Fatalf("legacy site = %+v", sites)
	}
	if len(store.Credentials()) != 1 || len(store.SavedProxies()) != 1 {
		t.Fatalf("legacy credentials/proxies were not preserved")
	}
	if v, ok := store.TunnelWindowPlacement("t1"); !ok || v.Width != 1100 {
		t.Fatalf("legacy window placement = %+v ok=%v", v, ok)
	}
	backup, err := os.ReadFile(path + ".pre-upgrade.bak")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(backup, protected) {
		t.Fatal("upgrade backup does not match the legacy encrypted file")
	}

	// Saving an edited site must preserve the legacy flag and unrelated data.
	sites[0].Name = "改名后的站点"
	if err := store.PutSite(sites[0]); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Credentials()) != 1 || len(reopened.SavedProxies()) != 1 {
		t.Fatal("unrelated legacy data was dropped on save")
	}
	if reopened.Sites()[0].Name != "改名后的站点" || !reopened.Sites()[0].AllowAutofill {
		t.Fatalf("reopened site = %+v", reopened.Sites()[0])
	}
	// The backup is one-shot and still contains the original version.
	again, err := os.ReadFile(path + ".pre-upgrade.bak")
	if err != nil || !bytes.Equal(again, protected) {
		t.Fatal("pre-upgrade backup was overwritten")
	}
}

func TestSettingsKeepAliveDefaultsAndOverrides(t *testing.T) {
	var legacy Settings
	if got := legacy.EffectiveKeepAliveSeconds(); got != 30 {
		t.Fatalf("legacy keepalive = %d", got)
	}
	disabled := Settings{KeepAliveSet: true, KeepAliveSeconds: 0}
	if got := disabled.EffectiveKeepAliveSeconds(); got != 0 {
		t.Fatalf("disabled keepalive = %d", got)
	}
	enabled := Settings{KeepAliveSet: true, KeepAliveSeconds: 60}
	if got := enabled.EffectiveKeepAliveSeconds(); got != 60 {
		t.Fatalf("enabled keepalive = %d", got)
	}
}

func TestSettingsThemeDefaultsAndOverrides(t *testing.T) {
	var legacy Settings
	if got := legacy.EffectiveTheme(); got != "system" {
		t.Fatalf("legacy theme = %q", got)
	}
	if got := (Settings{Theme: "dark"}).EffectiveTheme(); got != "dark" {
		t.Fatalf("dark theme = %q", got)
	}
	if got := (Settings{Theme: "light"}).EffectiveTheme(); got != "light" {
		t.Fatalf("light theme = %q", got)
	}
}
