//go:build windows

package mullvadruntime

import (
	"context"
	"embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

//go:embed extractor/7z.exe extractor/7z.dll extractor/License.txt extractor/README.md
var extractorFiles embed.FS

func extractArchive(ctx context.Context, archive, destination string) error {
	tools := filepath.Join(destination, ".extractor")
	if err := os.MkdirAll(tools, 0755); err != nil {
		return err
	}
	for _, name := range []string{"7z.exe", "7z.dll", "License.txt", "README.md"} {
		data, err := extractorFiles.ReadFile("extractor/" + name)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tools, name), data, 0755); err != nil {
			return err
		}
	}
	command := exec.CommandContext(ctx, filepath.Join(tools, "7z.exe"), "x", archive, "-o"+destination, `Browser\*`, "-ssc", "-y", "-bso0", "-bsp0", "-sccUTF-8")
	command.Dir = tools
	command.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("解包浏览器组件失败：%w %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}
