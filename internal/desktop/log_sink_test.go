package desktop

import (
	"bytes"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogSinkRedactsBeforeWriting(t *testing.T) {
	var buf bytes.Buffer
	writer := redactingWriter{w: &buf}
	input := []byte("open https://user:pass@example.com/path?token=abc#frag\npassword=hunter2\n")
	n, err := writer.Write(input)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(input) {
		t.Fatalf("Write returned %d, want %d", n, len(input))
	}
	out := buf.String()
	for _, forbidden := range []string{"user:pass", "token=abc", "#frag", "hunter2"} {
		if strings.Contains(out, forbidden) {
			t.Fatalf("log sink still contains %q: %s", forbidden, out)
		}
	}
	for _, required := range []string{"[redacted]@", "password=[redacted]", "/path"} {
		if !strings.Contains(out, required) {
			t.Fatalf("log sink lost %q: %s", required, out)
		}
	}
}

func TestLogRedactionStripsURLQueryAndFragment(t *testing.T) {
	out := redactLogText("https://example.com/path?token=abc&user=bob#section")
	if strings.Contains(out, "token") || strings.Contains(out, "user=bob") || strings.Contains(out, "#section") {
		t.Fatalf("URL query/fragment was not stripped: %q", out)
	}
	if !strings.Contains(out, "https://example.com/path") {
		t.Fatalf("URL base was lost: %q", out)
	}
}

func TestDesktopLogReachesFileAndLiveViewWithoutStderr(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.log")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	stderr, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	if err := stderr.Close(); err != nil {
		t.Fatal(err)
	}
	live := make(chan string, 1)
	logger := log.New(appLogOutput(file, live, stderr), "", 0)
	logger.Print("browserhost[local]: Cloudflare Turnstile 加载失败 token=private-value")
	select {
	case line := <-live:
		disk := readLogTail(path, 1)
		event, ok := parseLogLine(line)
		if !ok || len(disk) != 1 || disk[0].Text != event.Text || event.Source != "browser" || event.Level != "ERROR" || strings.Contains(line, "private-value") {
			t.Fatalf("inconsistent log entries: live=%+v disk=%+v", event, disk)
		}
	default:
		t.Fatal("the live log did not receive the message after stderr failed")
	}
}

func TestBrowserStderrPrivacy(t *testing.T) {
	for _, input := range []string{
		"JavaScript Error: https://sensitive.test/private-document",
		"[WARN] page data: account information",
		"browser: 网页报告 Cloudflare Turnstile 验证失败，错误码 300030 private document",
	} {
		if got := browserDiagnostic(input); got != "" {
			t.Fatalf("arbitrary browser stderr was retained: %q", got)
		}
	}
	for input, want := range map[string]string{
		"2026/12/11 10:00:00 browser: 网页报告 Cloudflare Turnstile 验证失败，错误码 300030": "browser: 网页报告 Cloudflare Turnstile 验证失败，错误码 300030",
		"mullvad control closed: private document":                               "浏览器内核控制连接已关闭",
		"Failed to launch tab subprocess in private profile path":                "浏览器内核子进程启动失败",
	} {
		if got := browserDiagnostic(input); got != want {
			t.Fatalf("diagnostic = %q, want %q", got, want)
		}
	}
}
