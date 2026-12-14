package mullvad

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

// TestPreparedRuntime uses the same window handshake and tab bindings as site
// restoration. All generated browser data lives in the install staging area.
func TestPreparedRuntime(ctx context.Context, directory string) error {
	workspace, err := os.MkdirTemp(filepath.Dir(directory), ".probe-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(workspace)
	// Gecko's sandbox children can keep images mapped after the launcher exits.
	// Run identical, independently copied files so the tree we publish has never
	// been mapped. Hold the verified source (including its managed policy) while
	// copying; Start verifies the copy again before executing it.
	verified, err := mullvadruntime.VerifyBrowser(directory)
	if err != nil {
		return err
	}
	trial := filepath.Join(workspace, "Browser")
	err = os.CopyFS(trial, os.DirFS(verified.Directory))
	verified.Close()
	if err != nil {
		return fmt.Errorf("复制试运行内核失败：%w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	s, err := Start(ctx, Options{
		Executable: filepath.Join(trial, "mullvadbrowser.exe"),
		ProfileDir: filepath.Join(workspace, "profile"),
		ProxyAddr:  "127.0.0.1:1",
	})
	if err != nil {
		return err
	}
	defer s.Close()
	var tab struct{ Context string }
	if err := s.Call(ctx, "tab.create", nil, &tab); err != nil {
		return err
	}
	if tab.Context == "" {
		return fmt.Errorf("试开标签未返回标识")
	}
	if err := s.Call(ctx, "tab.bind", map[string]string{"context": tab.Context}, nil); err != nil {
		return err
	}
	doc, err := s.Document(ctx, tab.Context)
	if err != nil {
		return err
	}
	if doc.URL != "about:blank" {
		return fmt.Errorf("试开标签未显示空白页")
	}
	return nil
}
