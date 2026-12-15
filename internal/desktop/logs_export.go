package desktop

import (
	"log"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/wailsapp/wails/v3/pkg/application"
)

var (
	logSecretPattern      = regexp.MustCompile(`(?i)(password|passwd|pwd|token|secret|authorization|proxy-authorization)\s*[:=]\s*("[^"]*"|\S+)`)
	logURLUserPattern     = regexp.MustCompile(`(https?://)[^/\s:@]+:[^/\s@]+@`)
	logURLQueryPattern    = regexp.MustCompile(`(?i)(https?://[^\s"'<>?#]+)\?[^\s"'<>#]*`)
	logURLFragmentPattern = regexp.MustCompile(`(?i)(https?://[^\s"'<>#]+)#[^\s"'<>]*`)
	logKeyPattern         = regexp.MustCompile(`(?s)-----BEGIN [^-]*PRIVATE KEY-----.*?-----END [^-]*PRIVATE KEY-----`)
)

// redactLogText removes common secret shapes before a line reaches app.log,
// stderr, the UI log stream, or an exported log file.
func redactLogText(text string) string {
	text = logURLUserPattern.ReplaceAllString(text, `${1}[redacted]@`)
	text = logURLQueryPattern.ReplaceAllString(text, `$1`)
	text = logURLFragmentPattern.ReplaceAllString(text, `$1`)
	text = logSecretPattern.ReplaceAllString(text, `$1=[redacted]`)
	text = logKeyPattern.ReplaceAllString(text, `[redacted private key]`)
	return text
}

func (d *desktopApp) onLogsExport(_ *application.CustomEvent) {
	if d.logPath == "" {
		d.emitLogsExportError("日志文件尚未初始化")
		return
	}
	raw, err := os.ReadFile(d.logPath)
	if err != nil {
		d.emitLogsExportError("读取日志失败：" + err.Error())
		return
	}
	outPath := filepath.Join(filepath.Dir(d.logPath), "export-"+time.Now().Format("20060102-150405.000000000")+".log")
	if err := atomicfile.Create(outPath, []byte(d.redactExportLogText(string(raw)))); err != nil {
		d.emitLogsExportError("写入日志失败：" + err.Error())
		return
	}
	log.Printf("logs exported: %s", outPath)
	if d.app != nil {
		d.app.Event.Emit("logs:exported", map[string]string{"path": outPath})
	}
}

func (d *desktopApp) emitLogsExportError(message string) {
	log.Printf("logs export: %s", message)
	if d.app != nil {
		d.app.Event.Emit("logs:export-error", map[string]string{"message": message})
	}
}
