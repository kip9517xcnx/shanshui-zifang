package mullvad

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestWindowModeReappliesPreferencesOnExistingProfile(t *testing.T) {
	opts := Options{ProfileDir: t.TempDir(), ProxyAddr: "127.0.0.1:2345"}
	for _, independent := range []bool{false, true, false} {
		opts.Standalone = independent
		if err := prepareProfile(opts); err != nil {
			t.Fatal(err)
		}
		prefs, err := os.ReadFile(filepath.Join(opts.ProfileDir, "user.js"))
		if err != nil {
			t.Fatal(err)
		}
		want := `user_pref("privacy.resistFingerprinting.letterboxing", ` + strconv.FormatBool(independent) + ");"
		if !strings.Contains(string(prefs), want) {
			t.Fatalf("missing %s", want)
		}
		caption := `user_pref("browser.tabs.inTitlebar", 0);`
		if independent {
			caption = `user_pref("browser.tabs.inTitlebar", 1);`
		}
		if !strings.Contains(string(prefs), caption) {
			t.Fatalf("missing %s", caption)
		}
		for _, pref := range []string{
			`user_pref("layers.gpu-process.startup_timeout_ms", 4000);`,
			`user_pref("layers.gpu-process.max_launch_attempts", 1);`,
		} {
			if strings.Contains(string(prefs), pref) != independent {
				t.Errorf("standalone=%t: unexpected GPU startup preference for %s", independent, pref)
			}
		}
	}
}

func TestExistingStandaloneProfileUsesNativeLetterboxing(t *testing.T) {
	opts := Options{ProfileDir: t.TempDir(), ProxyAddr: "127.0.0.1:2345", Standalone: true}
	chromeDir := filepath.Join(opts.ProfileDir, "chrome")
	if err := os.MkdirAll(chromeDir, 0700); err != nil {
		t.Fatal(err)
	}
	cssPath := filepath.Join(chromeDir, "userChrome.css")
	if err := os.WriteFile(cssPath, []byte("#tabbrowser-tabbox.letterboxing { --letterboxing-vertical-alignment: start !important; }"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareProfile(opts); err != nil {
		t.Fatal(err)
	}
	prefs, err := os.ReadFile(filepath.Join(opts.ProfileDir, "user.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prefs), `user_pref("privacy.resistFingerprinting.letterboxing", true);`) {
		t.Fatal("standalone browser must retain Gecko's protected viewport")
	}
	for _, pref := range []string{
		"privacy.resistFingerprinting.letterboxing.dimensions",
		"privacy.resistFingerprinting.letterboxing.vcenter",
		"privacy.resistFingerprinting.letterboxing.rememberSize",
	} {
		if strings.Contains(string(prefs), pref) {
			t.Fatalf("standalone decoration must preserve the runtime's %s preference", pref)
		}
	}
	css, err := os.ReadFile(cssPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(css), "letterboxing") {
		t.Fatalf("profile stylesheet still overrides native letterboxing: %s", css)
	}
}
