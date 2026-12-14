package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactLogText(t *testing.T) {
	input := "2026/01/01 password=secret123 token: abc https://user:pass@example.com/x\n" +
		"-----BEGIN OPENSSH PRIVATE KEY-----\nAAAA\n-----END OPENSSH PRIVATE KEY-----\n"
	out := redactLogText(input)
	for _, secret := range []string{"secret123", "abc", "user:pass", "AAAA"} {
		if strings.Contains(out, secret) {
			t.Fatalf("redacted log still contains %q:\n%s", secret, out)
		}
	}
	for _, marker := range []string{"password=[redacted]", "token=[redacted]", "[redacted]@", "[redacted private key]"} {
		if !strings.Contains(out, marker) {
			t.Fatalf("redacted log missing %q:\n%s", marker, out)
		}
	}
}

func TestLogsExportWritesRedactedFile(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "app.log")
	if err := os.WriteFile(logPath, []byte("password=hunter2\nnormal line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{logPath: logPath}
	d.onLogsExport(nil)
	entries, err := filepath.Glob(filepath.Join(dir, "export-*.log"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("export files = %v, err = %v", entries, err)
	}
	raw, err := os.ReadFile(entries[0])
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "hunter2") {
		t.Fatalf("export contains secret: %s", text)
	}
	if !strings.Contains(text, "password=[redacted]") || !strings.Contains(text, "normal line") {
		t.Fatalf("export content = %s", text)
	}
}
