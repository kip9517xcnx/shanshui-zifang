//go:build !windows

package mullvadruntime

import (
	"context"
	"fmt"
)

func extractArchive(context.Context, string, string) error {
	return fmt.Errorf("浏览器组件安装当前支持 Windows x64")
}
