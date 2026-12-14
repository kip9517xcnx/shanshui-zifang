//go:build !windows

package mullvadruntime

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
)

func openPinned(path string, directory bool) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if (directory && !info.IsDir()) || (!directory && !info.Mode().IsRegular()) {
		return nil, fmt.Errorf("组件路径类型无效")
	}
	return os.Open(path)
}

func policyCreationBusy(error) bool { return false }

func createUpdatePolicy(path string) error {
	// Keep temporary data outside the tree being checked by other readers.
	f, err := os.CreateTemp(filepath.Dir(filepath.Dir(filepath.Dir(path))), ".browser-policy-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.WriteString(updatePolicy); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return atomicfile.MoveNew(f.Name(), path)
}
