//go:build !windows

package atomicfile

import (
	"os"
	"path/filepath"
)

func openPrivate(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
}
func Replace(staged, path string) error {
	if err := os.Rename(staged, path); err != nil {
		return err
	}
	return syncParent(path)
}
func MoveNew(staged, path string) error {
	if err := os.Link(staged, path); err != nil {
		return err
	}
	if err := os.Remove(staged); err != nil {
		return err
	}
	return syncParent(path)
}
func syncParent(path string) error {
	d, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func removeOnClose(_ *os.File, _ bool) error { return nil }

func MoveDir(staged, path string) error {
	if _, err := os.Lstat(path); err == nil {
		return os.ErrExist
	} else if !os.IsNotExist(err) {
		return err
	}
	return Replace(staged, path)
}

func exportDirectoryName(root *os.Root) (string, error) { return filepath.EvalSymlinks(root.Name()) }
