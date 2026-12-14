package desktop

import (
	"crypto/sha256"
	"debug/buildinfo"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsercache"
)

var browserExecutableMu sync.Mutex

const browserExecutableDir = "runtime/browser"
const browserExecutableName = "shanshui-browser.exe"

// Only the content-addressed copy is reserved for control mode. The portable
// manager can be renamed, including to the same filename, outside that layout.
func isGeneratedBrowserExecutable(executable string) bool {
	if !strings.EqualFold(filepath.Base(executable), browserExecutableName) {
		return false
	}
	versionDir := filepath.Dir(executable)
	storeDir := filepath.Dir(versionDir)
	relativeStore := filepath.Join(filepath.Base(filepath.Dir(storeDir)), filepath.Base(storeDir))
	if !strings.EqualFold(relativeStore, filepath.FromSlash(browserExecutableDir)) {
		return false
	}
	digest, err := hex.DecodeString(filepath.Base(versionDir))
	return err == nil && len(digest) == sha256.Size
}

// The manager already contains the standalone browser entry point. Publish
// its exact bytes under a content-addressed path so an upgrade can coexist
// with controllers that Windows still has open.
func ensureBrowserExecutable(executable string) (string, error) {
	browserExecutableMu.Lock()
	defer browserExecutableMu.Unlock()
	data, err := os.ReadFile(executable)
	if err != nil {
		return "", fmt.Errorf("读取内置浏览器程序失败：%w", err)
	}
	sum := sha256.Sum256(data)
	directory := filepath.Join(filepath.Dir(executable), browserExecutableDir, fmt.Sprintf("%x", sum))
	if err := os.MkdirAll(directory, 0o755); err != nil {
		return "", fmt.Errorf("创建浏览器程序目录失败：%w", err)
	}
	path := filepath.Join(directory, browserExecutableName)
	if _, statErr := os.Lstat(path); errors.Is(statErr, os.ErrNotExist) {
		if err = atomicfile.Create(path, data); err == nil {
			browsercache.Prune(directory, browsercache.Layout{
				browserExecutableName: isControllerCopy,
			})
			return path, nil
		} else if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("准备内置浏览器程序失败：%w", err)
		}
	}
	err = atomicfile.CreateOrVerify(path, data)
	if errors.Is(err, os.ErrExist) {
		err = atomicfile.Write(path, data)
	}
	if err != nil {
		return "", fmt.Errorf("准备内置浏览器程序失败：%w", err)
	}
	return path, nil
}

func isControllerCopy(f *os.File, digest string) bool {
	info, err := buildinfo.Read(f)
	// Accept the previous module identity when reclaiming verified controllers
	// created before the repository rename.
	return err == nil && (info.Path == "github.com/shanshuiapi/shanshui-zifang" ||
		info.Path == "github.com/shanshui/shanshui") &&
		info.Main.Path == info.Path && browsercache.Matches(f, digest)
}
