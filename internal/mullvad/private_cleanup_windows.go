//go:build windows

package mullvad

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

var privateProfileName = regexp.MustCompile(`^ephemeral-[0-9a-f]{16}-[0-9]+$`)

// CleanupPrivateProfiles runs while the caller owns the instance's persistent
// profile. Private sessions always start in a fresh MkdirTemp directory.
func CleanupPrivateProfiles(dir, instanceID string) error {
	if strings.TrimSpace(instanceID) == "" || !filepath.IsAbs(dir) {
		return errors.New("缺少独立浏览器临时资料目录或实例身份")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for path := filepath.Clean(dir); ; path = filepath.Dir(path) {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if isProfileReparsePoint(info) {
			return errors.New("浏览器临时资料根目录已被重定向")
		}
		if filepath.Dir(path) == path {
			break
		}
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() && privateProfileName.MatchString(entry.Name()) {
			if err := cleanPrivateProfile(root, entry.Name(), instanceMarkerValue(instanceID)); err != nil {
				return err
			}
		}
	}
	return nil
}

func cleanPrivateProfile(root *os.Root, name, owner string) error {
	fi, err := root.Lstat(name)
	if err != nil || !fi.IsDir() || isProfileReparsePoint(fi) {
		return err
	}
	profile, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer profile.Close()
	marker, err := profile.Lstat(instanceMarker)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !marker.Mode().IsRegular() || isProfileReparsePoint(marker) || marker.Size() != int64(len(owner)) {
		return err
	}
	contents, err := profile.ReadFile(instanceMarker)
	if err != nil || string(contents) != owner {
		return err
	}
	// Nothing in an inspected profile may redirect cleanup into another directory.
	var redirected bool
	err = fs.WalkDir(profile.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err == nil && isProfileReparsePoint(info) {
			redirected = true
			return fs.SkipAll
		}
		return err
	})
	if err != nil || redirected {
		return err
	}
	lease, err := openInstanceLease(profile.Name(), windows.FILE_SHARE_DELETE)
	if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		return nil
	}
	if err != nil {
		return err
	}
	defer lease.Close()
	if err := checkProfileAvailable(profile.Name()); err != nil {
		if errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
			return nil
		}
		return err
	}
	// Windows pins an open Root directory. Release it before removing the tree.
	// The caller's instance lock and the profile lease still exclude running sessions.
	if err := profile.Close(); err != nil {
		return err
	}
	if err := root.RemoveAll(name); err != nil {
		return fmt.Errorf("清理浏览器临时资料失败：%w", err)
	}
	return nil
}

func isProfileReparsePoint(info fs.FileInfo) bool {
	return info.Sys().(*syscall.Win32FileAttributeData).FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}
