package browserpasswords

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

func TestNSSRejectsModifiedDependencyBeforeLoading(t *testing.T) {
	dir := t.TempDir()
	version := fmt.Sprintf("{\"version\":%q,\"architecture\":\"windows-x86_64\",\"channel\":\"release\"}\n", mullvadruntime.Required().Version)
	if err := os.WriteFile(filepath.Join(dir, "version.json"), []byte(version), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mozglue.dll"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	err := withNSS(t.TempDir(), dir, func(func(string) (string, error)) error { t.Fatal("reached NSS"); return nil })
	if err == nil || !strings.Contains(err.Error(), "mozglue.dll 校验失败") {
		t.Fatalf("expected digest failure before loading, got %v", err)
	}
}
