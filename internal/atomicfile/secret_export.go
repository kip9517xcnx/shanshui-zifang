package atomicfile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Only directory names are recorded here. A durable intent precedes the first
// plaintext byte, so interrupted exports can be cleaned even on removable drives.
var exportMu sync.Mutex

func WriteSecret(path string, data []byte, ledger string) error {
	return publishSecret(path, data, ledger, Replace)
}
func CreateSecret(path string, data []byte, ledger string) error {
	return publishSecret(path, data, ledger, MoveNew)
}

func publishSecret(path string, data []byte, ledger string, publish func(string, string) error) error {
	exportMu.Lock()
	defer exportMu.Unlock()
	if err := os.MkdirAll(ledger, 0700); err != nil {
		return err
	}
	// One disconnected destination must not prevent exporting to another one.
	_ = cleanExports(ledger)
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := exportDirectoryName(root)
	if err != nil {
		return err
	}
	abs = filepath.Join(dir, filepath.Base(abs))
	id := rand.Text()
	marker := filepath.Join(ledger, id+".pending")
	tmp := filepath.Join(dir, ".shanshui-export-"+id+".tmp")
	if err = Create(marker, []byte(dir)); err != nil {
		return err
	}
	err = stageAndPublish(tmp, abs, data, publish, true)
	// On write errors keep the intent until we know the plaintext is gone.
	if err == nil {
		_ = os.Remove(marker)
	} else {
		_ = cleanExport(ledger, filepath.Base(marker))
	}
	return err
}

func CleanExports(ledger string) error {
	exportMu.Lock()
	defer exportMu.Unlock()
	return cleanExports(ledger)
}
func cleanExports(ledger string) error {
	entries, err := os.ReadDir(ledger)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var first error
	for _, e := range entries {
		if !e.Type().IsRegular() || !strings.HasSuffix(e.Name(), ".pending") {
			continue
		}
		if err := cleanExport(ledger, e.Name()); err != nil && first == nil {
			first = err
		}
	}
	return first
}
func cleanExport(ledger, name string) error {
	marker := filepath.Join(ledger, name)
	dirBytes, err := os.ReadFile(marker)
	if err != nil {
		return err
	}
	dir := string(dirBytes)
	if !filepath.IsAbs(dir) {
		return fmt.Errorf("invalid export cleanup record")
	}
	// The selected directory may be offline or have been replaced by a junction.
	// Keep the record in either case and never follow a redirected cleanup path.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	resolved, err := exportDirectoryName(root)
	if err != nil {
		return err
	}
	if resolved != dir {
		return errors.New("导出目录已重定向，保留清理记录")
	}
	tmp := ".shanshui-export-" + strings.TrimSuffix(name, ".pending") + ".tmp"
	info, err := root.Lstat(tmp)
	if err == nil {
		if !info.Mode().IsRegular() {
			return errors.New("导出暂存路径已被其他文件类型占用")
		}
		err = root.Remove(tmp)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(marker)
}
