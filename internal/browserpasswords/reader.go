//go:build windows

package browserpasswords

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Entry is metadata for one password saved by WebView2 in a tunnel profile.
// The password itself is only returned by Reveal.
type Entry struct {
	ID        string
	Origin    string
	Host      string
	Username  string
	LastUsed  time.Time
	TimesUsed int64
	signon    string
	element   string
}

type storedEntry struct {
	Entry
	password []byte
}

const loginSelectColumns = `origin_url, username_value, password_element, signon_realm, date_last_used, date_created, times_used`

// List returns saved-password metadata for one tunnel browser. It never
// decrypts password values.
func List(dataDir, tunnelID string) ([]Entry, error) {
	rows, err := readLoginRows(dataDir, tunnelID, false)
	if err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(rows))
	for _, row := range rows {
		entries = append(entries, row.Entry)
	}
	return entries, nil
}

// Reveal decrypts one saved password selected by its stable entry ID.
func Reveal(dataDir, tunnelID, id string) (string, error) {
	rows, err := readLoginRows(dataDir, tunnelID, true)
	if err != nil {
		return "", err
	}
	var found *storedEntry
	for i := range rows {
		if rows[i].ID == id {
			found = &rows[i]
			break
		}
	}
	if found == nil {
		return "", fmt.Errorf("密码条目不存在或已被更新")
	}
	if len(found.password) == 0 {
		return "", fmt.Errorf("这条密码没有可解密的内容")
	}
	key, err := loadOSCryptKey(dataDir, tunnelID)
	if err != nil {
		return "", err
	}
	return decryptPasswordValue(key, found.password)
}

func readLoginRows(dataDir, tunnelID string, withPassword bool) ([]storedEntry, error) {
	path := loginDataPath(dataDir, tunnelID)
	if !fileExists(path) {
		return nil, nil
	}
	columns := loginSelectColumns
	if withPassword {
		columns += ", password_value"
	}
	query := "SELECT " + columns + " FROM logins WHERE blacklisted_by_user = 0 ORDER BY date_last_used DESC, date_created DESC"
	var out []storedEntry
	err := withLoginDB(path, func(db *sqliteDB) error {
		return db.queryRows(query, func(stmt uintptr) error {
			origin := columnText(stmt, 0)
			username := columnText(stmt, 1)
			passwordElement := columnText(stmt, 2)
			signonRealm := columnText(stmt, 3)
			lastUsed := webKitTime(columnInt64(stmt, 4))
			timesUsed := columnInt64(stmt, 6)
			var password []byte
			if withPassword {
				password = columnBlob(stmt, 7)
			}
			host := origin
			if parsed, err := url.Parse(origin); err == nil && parsed.Hostname() != "" {
				host = parsed.Hostname()
			}
			out = append(out, storedEntry{
				Entry: Entry{
					ID:        entryID(origin, username, passwordElement, signonRealm),
					Origin:    origin,
					Host:      host,
					Username:  username,
					LastUsed:  lastUsed,
					TimesUsed: timesUsed,
					signon:    signonRealm,
					element:   passwordElement,
				},
				password: password,
			})
			return nil
		})
	})
	if err != nil {
		return nil, fmt.Errorf("读取浏览器密码失败：%w", err)
	}
	return out, nil
}

func entryID(origin, username, passwordElement, signonRealm string) string {
	sum := sha1.Sum([]byte(strings.Join([]string{origin, username, passwordElement, signonRealm}, "\x00")))
	return hex.EncodeToString(sum[:12])
}

// webKitTime converts Chromium's microseconds-since-1601 timestamps.
func webKitTime(micros int64) time.Time {
	if micros <= 0 {
		return time.Time{}
	}
	seconds := micros/1_000_000 - 11_644_473_600
	nanos := (micros % 1_000_000) * 1_000
	return time.Unix(seconds, nanos)
}

func withLoginDB(path string, fn func(*sqliteDB) error) error {
	db, err := openSQLite(path, sqliteOpenReadOnly)
	if err == nil {
		runErr := fn(db)
		closeErr := db.Close()
		if runErr == nil {
			return closeErr
		}
		err = runErr
	}
	// The browser can hold a WAL lock while a page is open. Retry against a
	// private copy; the DB itself only contains ciphertext for passwords.
	copied, cleanup, copyErr := copyLoginDB(path)
	if copyErr != nil {
		if err != nil {
			return err
		}
		return copyErr
	}
	defer cleanup()
	copyDB, copyOpenErr := openSQLite(copied, sqliteOpenReadWrite)
	if copyOpenErr != nil {
		if err != nil {
			return err
		}
		return copyOpenErr
	}
	defer copyDB.Close()
	if runErr := fn(copyDB); runErr != nil {
		return runErr
	}
	return nil
}

func copyLoginDB(src string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "shanshui-browser-passwords-")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	dst := filepath.Join(dir, "Login Data")
	if err := copyFile(src, dst); err != nil {
		cleanup()
		return "", func() {}, err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		extra := src + suffix
		if fileExists(extra) {
			_ = copyFile(extra, dst+suffix)
		}
	}
	return dst, cleanup, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
