package main

import (
	"embed"

	"github.com/shanshuiapi/shanshui-zifang/internal/desktop"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed assets/tray-32.png
var trayIcon []byte

//go:embed VERSION
var versionText string

func main() {
	desktop.Run(assets, trayIcon, versionText)
}
