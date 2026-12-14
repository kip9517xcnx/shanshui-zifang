package mullvadruntime

import (
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"os"
	"unsafe"
)

func openPinned(path string, directory bool) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	// Deny writes and renames through verification and use. Open the reparse point
	// itself so a link cannot swap a verified file or subtree for another target.
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return nil, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("组件路径类型无效")
	}
	return os.NewFile(uintptr(h), path), nil
}

func policyCreationBusy(err error) bool {
	// An exclusive handle with delete disposition can surface as ACCESS_DENIED
	// until the writer clears the disposition and closes its handle.
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_DELETE_PENDING) || errors.Is(err, windows.ERROR_ACCESS_DENIED)
}

// Windows allows creating a child in a pinned directory, but not moving one
// in. The exclusive handle keeps other verifiers from reading partial bytes.
func createUpdatePolicy(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), path)
	defer f.Close()
	// A failed write or process exit removes its unpublished file on close.
	var remove byte = 1
	if err = windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, uint32(unsafe.Sizeof(remove))); err != nil {
		return err
	}
	if _, err = f.WriteString(updatePolicy); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	remove = 0
	return windows.SetFileInformationByHandle(h, windows.FileDispositionInfo, &remove, uint32(unsafe.Sizeof(remove)))
}
