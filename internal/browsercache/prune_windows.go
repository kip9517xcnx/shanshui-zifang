package browsercache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/windows"
)

// Prune runs after publishing and verifying a new version. Keep that version and
// the most recent usable previous one. An unknown or busy version is left alone
// and does not take the place of a verified fallback.
func Prune(current string, files Layout) {
	store := filepath.Dir(current)
	name := filepath.Join(filepath.Base(filepath.Dir(store)), filepath.Base(store))
	if name != filepath.Join("runtime", "browser") && name != filepath.Join("mullvad", "desktop-ui") {
		return
	}
	if !filepath.IsAbs(current) || !versionName(filepath.Base(current)) || len(files) == 0 {
		return
	}
	// Hold the path components in order so a junction or rename cannot redirect
	// a later file open. Readers and writers can still access sibling versions.
	var parents []string
	for dir := filepath.Clean(current); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		parents = append(parents, dir)
	}
	for _, path := range slices.Backward(parents) {
		dir := open(path, true, false)
		if dir == nil {
			return
		}
		defer dir.Close()
	}
	published, err := os.Stat(current)
	if err != nil {
		return
	}
	contents, err := os.ReadDir(current)
	if err != nil || len(contents) != len(files) {
		return
	}
	for _, entry := range contents {
		if files[entry.Name()] == nil || !entry.Type().IsRegular() {
			return
		}
	}
	entries, err := os.ReadDir(store)
	if err != nil {
		return
	}
	var older []os.FileInfo
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != filepath.Base(current) && versionName(entry.Name()) {
			// A newer directory may be another manager publishing concurrently.
			if info, err := entry.Info(); err == nil && !info.ModTime().After(published.ModTime()) {
				older = append(older, info)
			}
		}
	}
	if len(older) < 2 {
		return
	}
	slices.SortStableFunc(older, func(a, b os.FileInfo) int {
		return b.ModTime().Compare(a.ModTime())
	})
	kept := false
	for _, version := range older {
		if inspect(filepath.Join(store, version.Name()), files, kept) {
			kept = true
		}
	}
}

func versionName(name string) bool {
	if len(name) != sha256.Size*2 || name != strings.ToLower(name) {
		return false
	}
	_, err := hex.DecodeString(name)
	return err == nil
}

func inspect(path string, files Layout, remove bool) bool {
	dir := open(path, true, true)
	if dir == nil {
		return false
	}
	defer dir.Close()
	entries, err := dir.ReadDir(len(files) + 1)
	if err != nil || len(entries) != len(files) {
		return false
	}
	var handles []*os.File
	defer func() {
		for _, f := range handles {
			f.Close()
		}
	}()
	for _, entry := range entries {
		check := files[entry.Name()]
		if check == nil || !entry.Type().IsRegular() {
			return false
		}
		f := open(filepath.Join(path, entry.Name()), false, true)
		if f == nil {
			return false
		}
		handles = append(handles, f)
	}
	for _, f := range handles {
		if !files[filepath.Base(f.Name())](f, filepath.Base(path)) {
			return false
		}
	}
	if !remove {
		return true
	}
	// Only mark the verified handles for deletion. If one is in use (e.g. a
	// mapped executable), cancel the pending disposition on the others.
	for i, f := range handles {
		if !dispose(f, 1) {
			for _, marked := range handles[:i] {
				dispose(marked, 0)
			}
			return false
		}
	}
	for _, f := range handles {
		f.Close()
	}
	handles = nil
	return dispose(dir, 1)
}

func open(path string, directory, exclusive bool) *os.File {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil
	}
	access := uint32(windows.FILE_READ_ATTRIBUTES)
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE)
	if exclusive {
		access = windows.GENERIC_READ | windows.DELETE
		share = 0
	}
	h, err := windows.CreateFile(name, access, share, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory ||
		(!directory && info.NumberOfLinks != 1) {
		windows.CloseHandle(h)
		return nil
	}
	return os.NewFile(uintptr(h), path)
}

func dispose(f *os.File, flag byte) bool {
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &flag, 1) == nil
}
