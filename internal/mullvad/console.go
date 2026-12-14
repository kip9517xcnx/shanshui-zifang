package mullvad

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

var turnstileWarning = regexp.MustCompile(`^\[Cloudflare Turnstile\] Error: ([0-9]{6})\.?$`)

// Only return known messages. Console text and error arguments can contain private data.
func turnstileConsoleNotice(data []byte) string {
	if !bytes.Contains(data, []byte("Turnstile")) {
		return ""
	}
	var event struct {
		Params struct{ Type, Level, Text string }
	}
	if json.Unmarshal(data, &event) != nil {
		return ""
	}
	p := event.Params
	if p.Type != "console" || (p.Level != "warn" && p.Level != "error") {
		return ""
	}
	if match := turnstileWarning.FindStringSubmatch(p.Text); match != nil {
		return "Cloudflare Turnstile 验证失败，错误码 " + match[1]
	}
	if strings.HasPrefix(p.Text, "Failed to initialize Turnstile:") {
		return "Cloudflare Turnstile 验证组件初始化失败"
	}
	return ""
}
