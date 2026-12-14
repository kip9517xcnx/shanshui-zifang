package desktop

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestPasswordDialogCopyReturnsNativeOutcomeWithoutPlaintext(t *testing.T) {
	entries := []BrowserPasswordView{{ID: "account", Username: "fixture user"}, {ID: "empty"}}
	for _, tc := range []struct {
		name, id, field, wantWrite string
		clipboardBusy, revealError bool
		wantReveal, wantError      bool
	}{
		{name: "account", id: "account", field: "username", wantWrite: "fixture user"},
		{name: "password", id: "account", field: "password", wantWrite: "fixture password", wantReveal: true},
		{name: "unavailable clipboard", id: "account", field: "password", wantWrite: "fixture password", clipboardBusy: true, wantReveal: true, wantError: true},
		{name: "decrypt failure", id: "account", field: "password", revealError: true, wantReveal: true, wantError: true},
		{name: "empty account", id: "empty", field: "username", wantError: true},
		{name: "unknown field", id: "account", field: "other", wantError: true},
		{name: "show only", id: "account", wantReveal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var revealed, written bool
			reply := passwordActionReply(passwordAction{ID: tc.id, Copy: tc.field}, entries, func(id string) (string, error) {
				revealed = true
				if id != tc.id || tc.revealError {
					return "", errors.New("fixture lookup failed")
				}
				return "fixture password", nil
			}, func(value string) bool {
				written = true
				if value != tc.wantWrite {
					t.Error("incorrect clipboard value")
				}
				return !tc.clipboardBusy
			})
			if revealed != tc.wantReveal || written != (tc.wantWrite != "") || (reply["error"] != "") != tc.wantError || reply["id"] != tc.id {
				t.Fatal("incorrect action or acknowledgement")
			}
			if tc.field == "" {
				if reply["password"] != "fixture password" {
					t.Fatal("explicit reveal lost its value")
				}
				return
			}
			if _, ok := reply["password"]; ok {
				t.Fatal("copy returned plaintext")
			}
			if tc.wantError && (reply["copied"] != "" || reply["copy"] != tc.field) || !tc.wantError && reply["copied"] != tc.field {
				t.Fatal("incorrect copy outcome")
			}
		})
	}
}

func TestPasswordProfileRequiresUnlockedManagementWindowAndKnownBrowser(t *testing.T) {
	d := &desktopApp{mainWindow: &application.WebviewWindow{}, browserDataDir: t.TempDir()}
	other := &application.WebviewWindow{}
	if _, _, err := d.passwordProfile(d.mainWindow, "fixture"); err == nil {
		t.Fatal("missing store accepted")
	}
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	d.store = store
	if err := store.PutBrowser(route.Browser{ID: "fixture", Name: "Fixture"}); err != nil {
		t.Fatal(err)
	}
	for _, w := range []application.Window{nil, other} {
		if _, _, err := d.passwordProfile(w, "fixture"); err == nil {
			t.Fatal("non-management window accepted")
		}
	}
	d.portableLocked = true
	if _, _, err := d.passwordProfile(d.mainWindow, "fixture"); err == nil {
		t.Fatal("locked store accepted")
	}
	d.portableLocked = false
	if _, _, err := d.passwordProfile(d.mainWindow, "unknown"); err == nil {
		t.Fatal("unknown browser accepted")
	}
	if path, got, err := d.passwordProfile(d.mainWindow, "fixture"); err != nil || got != store || path != filepath.Join(d.browserHostDataDir("fixture"), "mullvad", "persistent") {
		t.Fatalf("wrong profile %q, %v", path, err)
	}
}
