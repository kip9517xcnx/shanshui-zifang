//go:build windows

package browserhost

import (
	"strings"
	"testing"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
)

func TestSecurityEventNames(t *testing.T) {
	if permissionName(com.COREWEBVIEW2_PERMISSION_KIND_GEOLOCATION) != "定位" {
		t.Fatal("unexpected geolocation permission name")
	}
	if permissionName(com.COREWEBVIEW2_PERMISSION_KIND_CAMERA) != "摄像头" {
		t.Fatal("unexpected camera permission name")
	}
	if scriptDialogName(com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_ALERT) != "alert" {
		t.Fatal("unexpected alert dialog name")
	}
	if scriptDialogName(com.COREWEBVIEW2_SCRIPT_DIALOG_KIND_BEFOREUNLOAD) != "beforeunload" {
		t.Fatal("unexpected beforeunload dialog name")
	}
}

func TestFilePickerGuardScript(t *testing.T) {
	for _, name := range []string{"showOpenFilePicker", "showSaveFilePicker", "showDirectoryPicker"} {
		if !strings.Contains(filePickerGuardScript, name) {
			t.Fatalf("file picker guard missing %s", name)
		}
	}
	if !strings.Contains(filePickerGuardScript, "type === 'file'") {
		t.Fatal("file picker guard does not intercept file inputs")
	}
	for _, name := range []string{"RTCPeerConnection", "webkitRTCPeerConnection", "getUserMedia", "getDisplayMedia"} {
		if !strings.Contains(privacyGuardScript, name) {
			t.Fatalf("privacy guard missing %s", name)
		}
	}
}

func TestFingerprintGuardScript(t *testing.T) {
	a := fingerprintGuardScript(1234)
	b := fingerprintGuardScript(1234)
	c := fingerprintGuardScript(5678)
	if a != b {
		t.Fatal("fingerprint script is not stable for the same seed")
	}
	if a == c {
		t.Fatal("fingerprint script is identical for different seeds")
	}
	for _, marker := range []string{"webdriver", "chrome.webview", "WebGLRenderingContext", "hardwareConcurrency", "getImageData", "AudioBuffer"} {
		if !strings.Contains(a, marker) {
			t.Fatalf("fingerprint script missing %s", marker)
		}
	}
	if fingerprintSeed("tunnel-1", "site") != fingerprintSeed("tunnel-1", "other") {
		t.Fatal("same tunnel must share a fingerprint seed")
	}
	if fingerprintSeed("tunnel-1", "site") == fingerprintSeed("tunnel-2", "site") {
		t.Fatal("different tunnels must not share a fingerprint seed")
	}
}

func TestChildTabOptionsClonePolicy(t *testing.T) {
	page := &Page{
		allowHosts:    []string{"internal.example.com"},
		permissions:   []string{"camera"},
		keepLogin:     true,
		allowWebRTC:   true,
		allowExternal: true,
	}
	opts := page.childTabOptions()
	if len(opts.AllowHosts) != 1 || opts.AllowHosts[0] != "internal.example.com" {
		t.Fatalf("allow hosts = %#v", opts.AllowHosts)
	}
	if len(opts.Permissions) != 1 || opts.Permissions[0] != "camera" {
		t.Fatalf("permissions = %#v", opts.Permissions)
	}
	if !opts.KeepLogin || !opts.AllowWebRTC || !opts.AllowExternal {
		t.Fatalf("flags = %#v", opts)
	}
	opts.AllowHosts[0] = "mutated.example.com"
	if page.allowHosts[0] != "internal.example.com" {
		t.Fatal("child options aliased the page whitelist")
	}
}
