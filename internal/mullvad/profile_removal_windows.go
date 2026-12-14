//go:build windows

package mullvad

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// The manager owns the instance lock while staging. Only the managed Gecko
// directory moves. Its sibling is recoverable until the configuration commits.
func StageProfileRemoval(hostDir, id string) error {
	host, err := removalRoot(hostDir, id)
	if err != nil || host == nil {
		return err
	}
	defer host.Close()
	if _, err := host.Lstat("mullvad"); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if err := checkRemovalTree(host, "mullvad", id); err != nil {
		return err
	}
	// Keep the marker outside the tree so a partial cleanup can be retried.
	name := removalName(id)
	if err := host.Mkdir(name, 0700); err != nil {
		return err
	}
	marker := filepath.Join(name, instanceMarker)
	if err := host.WriteFile(marker, []byte(instanceMarkerValue(id)), 0600); err != nil {
		_ = host.Remove(marker)
		_ = host.Remove(name)
		return err
	}
	if err := host.Rename("mullvad", filepath.Join(name, "mullvad")); err != nil {
		_ = host.Remove(marker)
		_ = host.Remove(name)
		return err
	}
	return nil
}

func removalName(id string) string {
	return ".removed-mullvad-" + strings.TrimSpace(instanceMarkerValue(id))
}

// An interrupted delete has exactly one outcome, chosen by the encrypted
// configuration. A restored browser always gets its original directory back.
func ResolveProfileRemoval(hostDir, id string, deleted bool) error {
	name := removalName(id)
	if _, err := os.Lstat(filepath.Join(hostDir, name)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	host, err := removalRoot(hostDir, id)
	if err != nil || host == nil {
		return err
	}
	defer host.Close()
	info, err := host.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || isProfileReparsePoint(info) {
		return errors.New("待清理的浏览器资料目录异常")
	}
	marker := filepath.Join(name, instanceMarker)
	stamp, err := host.Lstat(marker)
	if errors.Is(err, fs.ErrNotExist) {
		// Interrupted before creating the marker or after clearing it. Only
		// an empty directory can be removed here.
		return host.Remove(name)
	}
	owner := instanceMarkerValue(id)
	if err != nil || !stamp.Mode().IsRegular() || isProfileReparsePoint(stamp) || stamp.Size() != int64(len(owner)) {
		return errors.New("无法确认待处理目录归属")
	}
	if data, err := host.ReadFile(marker); err != nil || string(data) != owner {
		return errors.New("待处理目录与此浏览器不匹配")
	}
	pending := filepath.Join(name, "mullvad")
	tree, err := host.Lstat(pending)
	switch {
	case errors.Is(err, fs.ErrNotExist): // Staging or cleanup interrupted at the rename.
	case err != nil:
		return err
	case !tree.IsDir() || isProfileReparsePoint(tree):
		return errors.New("待处理的浏览器资料目录异常")
	case deleted:
		if err := host.RemoveAll(pending); err != nil {
			return err
		}
	default:
		if _, err := host.Lstat("mullvad"); !errors.Is(err, fs.ErrNotExist) {
			return errors.New("已有浏览器资料，请检查待恢复的旧目录")
		}
		if err := host.Rename(pending, "mullvad"); err != nil {
			return err
		}
	}
	if err := host.Remove(marker); err != nil {
		return err
	}
	return host.Remove(name)
}

func removalRoot(dir, id string) (*os.Root, error) {
	if !filepath.IsAbs(dir) || strings.TrimSpace(id) == "" {
		return nil, errors.New("缺少独立浏览器目录或实例身份")
	}
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() || isProfileReparsePoint(info) {
			return nil, errors.New("浏览器资料目录已被重定向")
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	return os.OpenRoot(dir)
}

func checkRemovalTree(host *os.Root, name, id string) error {
	info, err := host.Lstat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() || isProfileReparsePoint(info) {
		return errors.New("浏览器资料目录已被重定向")
	}
	root, err := host.OpenRoot(name)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if isProfileReparsePoint(info) {
			return errors.New("浏览器资料内包含目录链接，请先检查")
		}
		return nil
	}); err != nil {
		return err
	}
	dirs, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	owned := false
	for _, d := range dirs {
		if d.IsDir() && d.Name() == "desktop-ui" {
			continue
		}
		if !d.IsDir() || d.Name() != "persistent" && !privateProfileName.MatchString(d.Name()) {
			return errors.New("资料目录有未识别的文件，请选择保留资料")
		}
		stamp, err := root.ReadFile(filepath.Join(d.Name(), instanceMarker))
		if err != nil || string(stamp) != instanceMarkerValue(id) {
			return errors.New("无法确认资料归属，请先用当前版本打开并关闭该浏览器")
		}
		dir := filepath.Join(root.Name(), d.Name())
		if err := checkProfileAvailable(dir); err != nil {
			return err
		}
		lease, err := lockInstanceProfile(dir)
		if err != nil {
			return err
		}
		if err := lease.Close(); err != nil {
			return err
		}
		owned = true
	}
	if !owned && len(dirs) > 0 {
		return errors.New("尚未确认浏览器资料归属")
	}
	return nil
}
