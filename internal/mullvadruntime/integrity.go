package mullvadruntime

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// VerifiedRuntime pins the checked files while Gecko or NSS can still load them.
type VerifiedRuntime struct {
	Directory string
	handles   []*os.File
}

func (v *VerifiedRuntime) Close() {
	for i := len(v.handles) - 1; i >= 0; i-- {
		v.handles[i].Close()
	}
	v.handles = nil
}

func VerifyBrowser(directory string) (*VerifiedRuntime, error) {
	release, err := compatibleRelease(directory)
	if err != nil {
		return nil, err
	}
	v, err := verifyRuntime(directory, release, nil)
	if err != nil {
		return nil, err
	}
	if err := v.PinUpdatePolicy(); err != nil {
		v.Close()
		return nil, err
	}
	return v, nil
}

// VerifyLibraries pins just the dependencies that a consumer will load.
func VerifyLibraries(directory string, names []string) (*VerifiedRuntime, error) {
	release, err := compatibleRelease(directory)
	if err != nil {
		return nil, err
	}
	return verifyRuntime(directory, release, append([]string{"version.json"}, names...))
}

func verifyRuntime(directory string, release Release, subset []string) (*VerifiedRuntime, error) {
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return nil, err
	}
	root, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, fmt.Errorf("打开浏览器组件目录失败：%w", err)
	}
	v := &VerifiedRuntime{Directory: root}
	if subset == nil {
		err = v.verifyTree(release.Files, release.Version != "")
	} else if err = v.pin(".", true, ""); err == nil {
		for _, name := range subset {
			if err = v.pin(name, false, release.Files[name]); err != nil {
				break
			}
		}
	}
	if err != nil {
		v.Close()
		return nil, err
	}
	return v, nil
}

func (v *VerifiedRuntime) pin(name string, directory bool, digest string) error {
	f, err := openPinned(filepath.Join(v.Directory, filepath.FromSlash(name)), directory)
	if err != nil {
		return fmt.Errorf("打开浏览器组件 %s 失败：%w", name, err)
	}
	v.handles = append(v.handles, f)
	if directory {
		return nil
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, f); err != nil {
		return fmt.Errorf("读取浏览器组件 %s 失败：%w", name, err)
	}
	if hex.EncodeToString(hash.Sum(nil)) != digest {
		return fmt.Errorf("浏览器组件 %s 校验失败，请重新准备组件", name)
	}
	return nil
}

func (v *VerifiedRuntime) verifyTree(files map[string]string, browserRelease bool) error {
	if len(files) == 0 {
		return fmt.Errorf("浏览器组件校验清单为空")
	}
	remaining := make(map[string]string, len(files))
	for name, digest := range files {
		remaining[strings.ToLower(name)] = digest
	}
	// Early manual installations also copied these four official assets to the root.
	aliases := map[string]string{
		"blank.pdf": "browser/blank.pdf", "confused_fox.pdf": "browser/confused_fox.pdf",
		"visualelements/visualelements_150.png": "browser/VisualElements/VisualElements_150.png",
		"visualelements/visualelements_70.png":  "browser/VisualElements/VisualElements_70.png",
	}
	err := filepath.WalkDir(v.Directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(v.Directory, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(relative)
		if entry.IsDir() {
			return v.pin(name, true, "")
		}
		key := strings.ToLower(name)
		digest, ok := remaining[key]
		if ok {
			delete(remaining, key)
		} else if browserRelease && key == updatePolicyPath {
			// Older installations lack the host's policy until their first managed launch.
			return v.pinExistingPolicy()
		} else if alias, found := aliases[key]; found {
			digest = files[alias]
		}
		if digest == "" {
			return fmt.Errorf("浏览器组件包含非官方文件 %s，请重新准备组件", name)
		}
		return v.pin(name, false, digest)
	})
	if err != nil {
		return err
	}
	for name := range remaining {
		return fmt.Errorf("浏览器组件缺少 %s", name)
	}
	return nil
}

// VerifyApplication pins the two files generated for the desktop browser UI using
// digests of this launch's verified source and compiled-in application resources.
func VerifyApplication(directory string, files map[string]string) (*VerifiedRuntime, error) {
	return verifyRuntime(directory, Release{Files: files}, nil)
}
