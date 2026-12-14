//go:build windows

package browserhost

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpasswords"
)

func TestInteractiveMullvadPasswordImport(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("fixed Mullvad runtime required")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	root := webViewDataDir(t)
	h, err := startHost(ctx, root, testBrowserArgs, false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.enableMullvad("shanshui.exe", root); err != nil {
		t.Fatal(err)
	}
	w, err := h.OpenTunnelWithOptions("fixture", "Password fixture", "connecting", PageOptions{KeepLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	w.prepareMullvadStartup("fixture", true)
	if w.mullvadStartup == nil {
		t.Fatal("no browser startup")
	}
	s, err := w.mullvadStartup.wait(w)
	if err != nil {
		t.Fatal(err)
	}
	for i, test := range []struct {
		username, password string
		want               bool
	}{{"demo", "synthetic,a", true}, {"demo", "synthetic,b", false}, {"demo2", "synthetic,c", true}} {
		var added bool
		err = s.Call(ctx, "login.import", map[string]string{"origin": "https://fixture.invalid", "username": test.username, "password": test.password}, &added)
		if err != nil || added != test.want {
			t.Fatalf("case %d: added=%v err=%v", i, added, err)
		}
	}
	w.closeWindowKernels()
	dir := filepath.Join(root, "mullvad", "persistent")
	rows, err := browserpasswords.ListMullvad(dir, os.Getenv("SHANSHUI_MULLVAD_DIR"))
	if err != nil || len(rows) != 2 {
		t.Fatalf("persistent fixture count %d, error %v", len(rows), err)
	}
	for _, row := range rows {
		if row.Username == "demo" {
			value, err := browserpasswords.RevealMullvad(dir, os.Getenv("SHANSHUI_MULLVAD_DIR"), row.ID)
			if err != nil || value != "synthetic,a" {
				t.Fatal("duplicate replaced the original synthetic login", err)
			}
			return
		}
	}
	t.Fatal("missing imported synthetic login")
}
