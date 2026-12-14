// Package browseridentity is the single source of truth for browser profile
// directory names, taskbar identity and external-navigation permission. The
// formulas intentionally match the pre-Route build so an upgrade keeps the
// existing WebView2 profile, cookies, passwords and taskbar entry.
package browseridentity

import (
	"crypto/sha1"
	"encoding/hex"
)

const LocalID = "__local__"

type Identity struct {
	ID              string
	HostKey         string
	DataDirKey      string
	WebViewIdentity string
	TaskbarID       string
	AllowExternal   bool
}

// For derives every identity field from a Browser. The local browser keeps the
// historical empty-host-key/default-directory/per-site-profile behavior.
func For(browserID, routeID string) Identity {
	if browserID == LocalID {
		return Identity{ID: LocalID, DataDirKey: "default"}
	}
	return Identity{
		ID:              browserID,
		HostKey:         browserID,
		DataDirKey:      HostDirKey(browserID),
		WebViewIdentity: browserID,
		TaskbarID:       browserID,
		AllowExternal:   routeID != "",
	}
}

// HostDirKey mirrors the historical browserhost directory key. The
// "browserhost:" prefix belongs here; callers must not add it again.
func HostDirKey(key string) string {
	if key == "" {
		return "default"
	}
	sum := sha1.Sum([]byte("browserhost:" + key))
	return "tunnel-" + hex.EncodeToString(sum[:8])
}

// ProfileDirName mirrors the historical WebView2 profile folder name.
func ProfileDirName(identity string) string {
	sum := sha1.Sum([]byte("tunnel:" + identity))
	return "tunnel-" + hex.EncodeToString(sum[:8])
}
