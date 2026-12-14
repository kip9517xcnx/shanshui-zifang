//go:build windows

package atomicfile

import (
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Both operations publish an already flushed file on the same volume.
func Replace(staged, path string) error { return move(staged, path, windows.MOVEFILE_REPLACE_EXISTING) }
func MoveNew(staged, path string) error { return move(staged, path, 0) }
func move(staged, path string, flags uint32) error {
	src, err := windows.UTF16PtrFromString(staged)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, flags|windows.MOVEFILE_WRITE_THROUGH)
}

// Set the same user-only ACL on the staging file and the published file, even
// when the chosen directory normally grants other users access.
func openPrivate(path string) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	var sa windows.SecurityAttributes
	sa.Length = uint32(unsafe.Sizeof(sa))
	sa.SecurityDescriptor = sd
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, 0, &sa, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

// A process exit closes the last handle and removes the unpublished plaintext.
// Clear the disposition only after Sync, immediately before publishing.
func removeOnClose(f *os.File, on bool) error {
	var flag byte
	if on {
		flag = 1
	}
	return windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &flag, 1)
}

func MoveDir(staged, path string) error { return move(staged, path, 0) }

// Resolve the directory on its open handle. EvalSymlinks alone leaves Windows
// junctions untouched, which can redirect cleanup after the original export.
func exportDirectoryName(root *os.Root) (string, error) {
	f, err := root.Open(".")
	if err != nil {
		return "", err
	}
	defer f.Close()
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(windows.Handle(f.Fd()), &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", err
		}
		if n < uint32(len(buf)) {
			return windows.UTF16ToString(buf[:n]), nil
		}
		buf = make([]uint16, n+1)
	}
}
