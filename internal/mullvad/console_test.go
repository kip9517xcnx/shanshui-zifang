package mullvad

import (
	"encoding/json"
	"testing"
)

func TestTurnstileConsoleNotice(t *testing.T) {
	for _, tc := range []struct{ name, kind, level, text, want string }{
		{"vendor warning", "console", "warn", "[Cloudflare Turnstile] Error: 300030.", "Cloudflare Turnstile 验证失败，错误码 300030"},
		{"error without punctuation", "console", "error", "[Cloudflare Turnstile] Error: 200500", "Cloudflare Turnstile 验证失败，错误码 200500"},
		{"initialization failed without a code", "console", "error", "Failed to initialize Turnstile: Error: network failure token=example", "Cloudflare Turnstile 验证组件初始化失败"},
		{"ordinary console text", "console", "error", "request failed: password=example", ""},
		{"extra text after code", "console", "warn", "[Cloudflare Turnstile] Error: 300030. token=example", ""},
		{"wrong length", "console", "warn", "[Cloudflare Turnstile] Error: 3000307.", ""},
		{"info", "console", "info", "[Cloudflare Turnstile] Error: 300030.", ""},
		{"unrelated exception", "javascript", "error", "[Cloudflare Turnstile] Error: 300030.", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message, err := json.Marshal(map[string]any{
				"method": "log.entryAdded",
				"params": map[string]any{
					"type": tc.kind, "level": tc.level, "text": tc.text,
					"args": []string{"private example"},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if got := turnstileConsoleNotice(message); got != tc.want {
				t.Fatalf("notice = %q, want %q", got, tc.want)
			}
		})
	}
}
