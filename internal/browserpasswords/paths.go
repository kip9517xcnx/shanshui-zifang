//go:build windows

package browserpasswords

import (
	"os"
	"path/filepath"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
)

// hostDirKey mirrors the browser host directory key. The formula lives in
// browseridentity so the main process, password reader and browserhost cannot
// drift apart.
func hostDirKey(tunnelID string) string {
	return browseridentity.HostDirKey(tunnelID)
}

// profileDirName mirrors browserhost.profileKey for a tunnel identity. The
// WebView2 profile folder is named "WV2Profile_" plus this value.
func profileDirName(tunnelID string) string {
	return browseridentity.ProfileDirName(tunnelID)
}

func hostDir(dataDir, tunnelID string) string {
	return filepath.Join(dataDir, "hosts", hostDirKey(tunnelID))
}

func loginDataPath(dataDir, tunnelID string) string {
	return filepath.Join(hostDir(dataDir, tunnelID), "EBWebView", "WV2Profile_"+profileDirName(tunnelID), "Login Data")
}

func localStatePath(dataDir, tunnelID string) string {
	return filepath.Join(hostDir(dataDir, tunnelID), "EBWebView", "Local State")
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}
