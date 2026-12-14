package profile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func TestApplyPendingProfileRestore(t *testing.T) {
	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profiles.dpapi")
	pending := profilePath + ".restore-pending"
	if err := os.WriteFile(profilePath, []byte("current"), 0o600); err != nil {
		t.Fatal(err)
	}
	candidate, err := securestore.Protect([]byte(`{"version":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pending, candidate, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPendingRestore(profilePath); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(profilePath)
	if err != nil || !bytes.Equal(current, candidate) {
		t.Fatalf("current = %q err=%v", current, err)
	}
	safety, err := os.ReadFile(profilePath + ".pre-restore.bak")
	if err != nil || string(safety) != "current" {
		t.Fatalf("safety = %q err=%v", safety, err)
	}
	if _, err := os.Stat(pending); !os.IsNotExist(err) {
		t.Fatalf("pending file was not consumed: %v", err)
	}
}

func TestApplyPendingProfileRestoreWithoutCurrent(t *testing.T) {
	dir := t.TempDir()
	profilePath := filepath.Join(dir, "profiles.dpapi")
	pending := profilePath + ".restore-pending"
	candidate, err := securestore.Protect([]byte(`{"version":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pending, candidate, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ApplyPendingRestore(profilePath); err != nil {
		t.Fatal(err)
	}
	current, err := os.ReadFile(profilePath)
	if err != nil || !bytes.Equal(current, candidate) {
		t.Fatalf("current = %q err=%v", current, err)
	}
}

func TestDamagedRestoreAndReplayPreserveCurrentAndRollback(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profiles.dpapi")
	old := writeLegacyEncrypted(t, p, State{Version: 3, Profiles: []Profile{{ID: "old"}}})
	next := writeLegacyEncrypted(t, filepath.Join(t.TempDir(), "new"), State{Version: 3, Profiles: []Profile{{ID: "new"}}})
	if e := StageRestore(p, next[:len(next)/2], ""); e == nil {
		t.Fatal("truncated backup accepted")
	}
	if e := StageRestore(p, next, ""); e != nil {
		t.Fatal(e)
	}
	pending := p + pendingRestoreSuffix
	packet, e := os.ReadFile(pending)
	if e != nil {
		t.Fatal(e)
	}
	bad := bytes.Clone(packet)
	bad = bad[:len(bad)/2]
	if e = os.WriteFile(pending, bad, 0600); e != nil {
		t.Fatal(e)
	}
	if e = ApplyPendingRestore(p); e == nil {
		t.Fatal("tampered restore published")
	}
	got, _ := os.ReadFile(p)
	if !bytes.Equal(got, old) {
		t.Fatal("lost current")
	}
	for range 2 {
		if e = os.WriteFile(pending, packet, 0600); e != nil {
			t.Fatal(e)
		}
		if e = ApplyPendingRestore(p); e != nil {
			t.Fatal(e)
		}
	}
	rollback, _ := os.ReadFile(p + ".pre-restore.bak")
	if !bytes.Equal(rollback, old) {
		t.Fatal("replay discarded rollback copy")
	}
}
