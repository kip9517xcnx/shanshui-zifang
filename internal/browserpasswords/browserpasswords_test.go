//go:build windows

package browserpasswords

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func TestProfilePathsMatchBrowserHost(t *testing.T) {
	if got := hostDirKey("tunnel-lswxwse"); got != "tunnel-cb7141a59f13bf86" {
		t.Fatalf("host dir key = %q", got)
	}
	if got := profileDirName("tunnel-lswxwse"); got != "tunnel-19a1f45ae6149192" {
		t.Fatalf("profile dir = %q", got)
	}
}

func TestListAndRevealSavedPassword(t *testing.T) {
	dataDir := t.TempDir()
	const tunnelID = "tunnel-test"
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	writeLocalState(t, dataDir, tunnelID, key)
	lastUsed := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	password := "s3cret-pass"
	writeLoginDB(t, dataDir, tunnelID, []loginRow{
		{
			origin: "https://example.test/login", username: "alice",
			passwordElement: "password", signonRealm: "https://example.test/",
			passwordValue: encryptV10(t, key, password), lastUsed: lastUsed,
		},
	})

	entries, err := List(dataDir, tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	entry := entries[0]
	if entry.Origin != "https://example.test/login" || entry.Host != "example.test" || entry.Username != "alice" {
		t.Fatalf("entry = %+v", entry)
	}
	if !entry.LastUsed.Equal(lastUsed) {
		t.Fatalf("last used = %v, want %v", entry.LastUsed, lastUsed)
	}
	got, err := Reveal(dataDir, tunnelID, entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != password {
		t.Fatalf("password = %q", got)
	}
}

func TestRevealLegacyDPAPIPassword(t *testing.T) {
	dataDir := t.TempDir()
	const tunnelID = "tunnel-legacy"
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	writeLocalState(t, dataDir, tunnelID, key)
	protected, err := securestore.Protect([]byte("legacy-pass"))
	if err != nil {
		t.Fatal(err)
	}
	writeLoginDB(t, dataDir, tunnelID, []loginRow{
		{
			origin: "https://legacy.test/", username: "bob",
			passwordElement: "password", signonRealm: "https://legacy.test/",
			passwordValue: protected,
		},
	})
	entries, err := List(dataDir, tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	got, err := Reveal(dataDir, tunnelID, entries[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "legacy-pass" {
		t.Fatalf("password = %q", got)
	}
}

func TestRevealRejectsAppBoundFormat(t *testing.T) {
	dataDir := t.TempDir()
	const tunnelID = "tunnel-v20"
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	writeLocalState(t, dataDir, tunnelID, key)
	writeLoginDB(t, dataDir, tunnelID, []loginRow{
		{
			origin: "https://v20.test/", username: "carol",
			passwordElement: "password", signonRealm: "https://v20.test/",
			passwordValue: append([]byte("v20"), 0, 1, 2, 3),
		},
	})
	entries, err := List(dataDir, tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %+v", entries)
	}
	if _, err := Reveal(dataDir, tunnelID, entries[0].ID); err == nil {
		t.Fatal("expected unsupported format error")
	}
}

func TestListFallsBackWhenDatabaseIsLocked(t *testing.T) {
	dataDir := t.TempDir()
	const tunnelID = "tunnel-locked"
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	writeLocalState(t, dataDir, tunnelID, key)
	writeLoginDB(t, dataDir, tunnelID, []loginRow{
		{
			origin: "https://locked.test/", username: "dave",
			passwordElement: "password", signonRealm: "https://locked.test/",
			passwordValue: encryptV10(t, key, "locked-pass"),
		},
	})
	locker, err := openSQLite(loginDataPath(dataDir, tunnelID), sqliteOpenReadWrite)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	if err := locker.execSQL("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	defer locker.execSQL("ROLLBACK")
	entries, err := List(dataDir, tunnelID)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Username != "dave" {
		t.Fatalf("entries = %+v", entries)
	}
}

func TestListMissingProfileReturnsEmpty(t *testing.T) {
	entries, err := List(t.TempDir(), "tunnel-missing")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("entries = %+v", entries)
	}
}

type loginRow struct {
	origin          string
	username        string
	passwordElement string
	signonRealm     string
	passwordValue   []byte
	lastUsed        time.Time
}

func writeLocalState(t *testing.T, dataDir, tunnelID string, key []byte) {
	t.Helper()
	statePath := localStatePath(dataDir, tunnelID)
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		t.Fatal(err)
	}
	protected, err := securestore.Protect(key)
	if err != nil {
		t.Fatal(err)
	}
	encoded := base64.StdEncoding.EncodeToString(append([]byte("DPAPI"), protected...))
	state := map[string]any{
		"os_crypt": map[string]any{"encrypted_key": encoded},
	}
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeLoginDB(t *testing.T, dataDir, tunnelID string, rows []loginRow) {
	t.Helper()
	path := loginDataPath(dataDir, tunnelID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := openSQLite(path, sqliteOpenReadWrite|sqliteOpenCreate)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := `CREATE TABLE logins (
		origin_url TEXT NOT NULL,
		username_element TEXT,
		username_value TEXT,
		password_element TEXT,
		password_value BLOB,
		signon_realm TEXT NOT NULL,
		date_created INTEGER NOT NULL DEFAULT 0,
		blacklisted_by_user INTEGER NOT NULL DEFAULT 0,
		times_used INTEGER DEFAULT 0,
		date_last_used INTEGER NOT NULL DEFAULT 0
	);`
	if err := db.execSQL(schema); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		created := row.lastUsed
		if created.IsZero() {
			created = time.Date(2025, 12, 1, 0, 0, 0, 0, time.UTC)
		}
		sql := fmt.Sprintf(
			`INSERT INTO logins (origin_url, username_element, username_value, password_element, password_value, signon_realm, date_created, blacklisted_by_user, times_used, date_last_used) VALUES ('%s', 'username', '%s', '%s', X'%s', '%s', %d, 0, 1, %d);`,
			sqlQuote(row.origin), sqlQuote(row.username), sqlQuote(row.passwordElement),
			hex.EncodeToString(row.passwordValue), sqlQuote(row.signonRealm),
			webkitMicros(created), webkitMicros(row.lastUsed),
		)
		if err := db.execSQL(sql); err != nil {
			t.Fatal(err)
		}
	}
}

func sqlQuote(value string) string {
	return strings.ReplaceAll(value, "'", "''")
}

func webkitMicros(value time.Time) int64 {
	if value.IsZero() {
		return 0
	}
	return (value.Unix() + 11_644_473_600) * 1_000_000
}

func encryptV10(t *testing.T, key []byte, password string) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := bytes.Repeat([]byte{0x2a}, 12)
	sealed := gcm.Seal(nil, nonce, []byte(password), nil)
	out := append([]byte("v10"), nonce...)
	return append(out, sealed...)
}
