package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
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
	original := "password=hunter2\nnormal line\nopen C:\\Fixture User\\private\\identity.pem: permission denied\ndial 203.0.113.27:22: connection refused\n"
	if err := os.WriteFile(logPath, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{logPath: logPath, portableLocked: true}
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
	for _, private := range []string{"hunter2", "Fixture User", "identity.pem", "203.0.113.27"} {
		if strings.Contains(text, private) {
			t.Fatalf("export contains private value %q: %s", private, text)
		}
	}
	unchanged, err := os.ReadFile(logPath)
	if err != nil || string(unchanged) != original {
		t.Fatalf("export changed local source log: %q, err=%v", unchanged, err)
	}
	if !d.portableLocked || d.store != nil {
		t.Fatal("export changed the locked configuration state")
	}
	if !strings.Contains(text, "password=[redacted]") || !strings.Contains(text, "normal line") {
		t.Fatalf("export content = %s", text)
	}
}

func TestExportLogRedactionAddressesPathsAndErrors(t *testing.T) {
	d := &desktopApp{}
	input := strings.Join([]string{
		`dial tcp 203.0.113.27:22: connectex: connection refused`,
		`retry target=203.0.113.27:22 after 5s`,
		`dial tcp [2001:db8::27]:443: i/o timeout`,
		`retry target=2001:0db8:0:0:0:0:0:27`,
		`lookup secret-gateway.example on 192.0.2.53:53: no such host`,
		`open C:\Users\Fixture User\Private Folder\settings.json: Access is denied.`,
		`open "C:\Users\Fixture User\Private Folder\settings.json": Access is denied.`,
		`open '\\fixture-files\Shared Folder\identity.pem': permission denied`,
		`open \\fixture-files\Shared Folder\identity.pem: permission denied`,
		`browserhost dir=C:\Private Folder\Data browser=retired-value endpoint=198.51.100.7:8080 failed`,
		`request https://login:password@secret-gateway.example/private-account/42?token=secret#section failed: HTTP 503`,
		`request socks5://login:password@203.0.113.27:1080 failed: EOF`,
		`request file:///C:/Users/Fixture%20User/Private%20Folder/account.txt failed`,
		`WebView2 Runtime 157.0.0.0; app version=1.0.8; net.OpError app.log profiles.dpapi shanshui.exe`,
		`open C:/Users/Fixture User/Private Folder/settings.json: Access is denied.`,
		`open "C:\\Users\\Fixture User\\Private Folder\\settings.json": Access is denied.`,
		`open \\?\C:\Users\Fixture User\Private Folder\settings.json: Access is denied.`,
		`open //fixture-files/Shared Folder/identity.pem: permission denied`,
	}, "\n")
	output := d.redactExportLogText(input)
	for _, private := range []string{"203.0.113.27", "2001:db8", "2001:0db8", "secret-gateway.example", "192.0.2.53", "198.51.100.7", "Fixture", "fixture-files", "Private Folder", "identity.pem", "private-account", "login", "password@", "secret#", "account.txt"} {
		if strings.Contains(output, private) {
			t.Errorf("export retained %q:\n%s", private, output)
		}
	}
	for _, diagnostic := range []string{"dial tcp", ":22: connectex: connection refused", "after 5s", "i/o timeout", "no such host", "Access is denied.", "permission denied", "browser=retired-value", "endpoint=", "HTTP 503", "EOF", "WebView2 Runtime 157.0.0.0", "version=1.0.8", "net.OpError", "app.log", "profiles.dpapi", "shanshui.exe"} {
		if !strings.Contains(output, diagnostic) {
			t.Errorf("export lost diagnostic %q:\n%s", diagnostic, output)
		}
	}
	lines := strings.Split(output, "\n")
	ipv4 := strings.Split(strings.TrimPrefix(lines[0], "dial tcp "), ":22")[0]
	if !strings.Contains(lines[1], "target="+ipv4+":22") || !strings.Contains(lines[11], "socks5://"+ipv4+":1080") {
		t.Errorf("same IPv4 lost correlation:\n%s", output)
	}
	ipv6 := strings.Split(strings.TrimPrefix(lines[2], "dial tcp "), ":443")[0]
	if !strings.Contains(lines[3], "target="+ipv6) {
		t.Errorf("equivalent IPv6 lost correlation:\n%s", output)
	}
	if strings.Count(output, "[path-") < 6 {
		t.Errorf("Windows and file paths were not recognized:\n%s", output)
	}
	if strings.Contains(input, "[host-") {
		t.Fatal("test input unexpectedly contains output markers")
	}
}

func TestExportLogRedactionConfiguredIdentities(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.PutServer(route.Server{ID: "server-fixture-id", Name: "SSH 专属入口", Host: "entry-fixture.internal", Port: 22, User: "fixture-operator", KeyPath: `C:\Keys Folder\private.pem`}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutProxy(route.Proxy{ID: "proxy-fixture-id", Name: "SOCKS 专属节点", Type: "socks5", Host: "proxy-fixture.internal", Port: 1080, Username: "fixture-proxy-user"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRoute(route.Route{ID: "route-fixture-id", Name: "业务私密链", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "server-fixture-id"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutBrowser(route.Browser{ID: "browser-fixture-id", Name: "私密浏览器名称", RouteID: "route-fixture-id"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutForwardRule(route.ForwardRule{ID: "forward-fixture-id", Name: "私密转发名称", ServerID: "server-fixture-id", RemoteHost: "backend-fixture.internal", RemotePort: 80}); err != nil {
		t.Fatal(err)
	}
	input := strings.Join([]string{
		`server saved: SSH 专属入口 (server-fixture-id)`,
		`server session server-fixture-id: retrying host=entry-fixture.internal user=fixture-operator`,
		`proxy=proxy-fixture-id name="SOCKS 专属节点" host=proxy-fixture.internal username=fixture-proxy-user`,
		`route=route-fixture-id name="业务私密链" failed`,
		`browserhost host="browser-fixture-id" browser="browser-fixture-id" name="私密浏览器名称"`,
		`forward=forward-fixture-id name="私密转发名称" target=backend-fixture.internal:80`,
		`open C:\Keys Folder\private.pem: permission denied`,
		`data=C:\Example Data\logs server=203.0.113.7 user=fixture-operator: connection refused`,
	}, "\n")
	d := &desktopApp{store: store}
	output := d.redactExportLogText(input)
	for _, private := range []string{"fixture-id", "专属", "私密", "业务", "fixture.internal", "fixture-operator", "fixture-proxy-user", "Keys Folder", "private.pem", "203.0.113.7", "Example Data"} {
		if strings.Contains(output, private) {
			t.Errorf("configured identity %q was retained:\n%s", private, output)
		}
	}
	if !strings.Contains(output, "user=[user-1]: connection refused") {
		t.Errorf("path suffix fields were not processed:\n%s", output)
	}
	for _, kind := range []string{"server", "proxy", "route", "browser", "forward", "host", "user", "path"} {
		if !strings.Contains(output, "["+kind+"-") {
			t.Errorf("missing %s pseudonym:\n%s", kind, output)
		}
	}
	if !strings.Contains(output, "server saved: [server-1] ([server-1])") || !strings.Contains(output, "server session [server-1]: retrying") {
		t.Errorf("server ID/name correlation was lost:\n%s", output)
	}
}

func TestExportLogRedactionKnownTokenBoundariesAndLiveLog(t *testing.T) {
	r := &exportLogRedactor{aliases: map[string]string{}, counts: map[string]int{}}
	r.identity("user", "operator")
	r.identity("route", "A")
	output := r.redact("user=operator unsupported_operator operator-extra\nroute A: failed\nAUTH_FAILED connection refused\n")
	for _, required := range []string{"user=[user-1]", "unsupported_operator", "operator-extra", "route [route-1]: failed", "AUTH_FAILED", "connection refused"} {
		if !strings.Contains(output, required) {
			t.Errorf("token boundary handling lost %q in %q", required, output)
		}
	}
	input := `open C:\Fixture User\data\app.log: dial 203.0.113.27:22 password=private-value`
	local := redactLogText(input)
	if !strings.Contains(local, `C:\Fixture User\data\app.log`) || !strings.Contains(local, "203.0.113.27:22") || strings.Contains(local, "private-value") {
		t.Fatalf("local log handling changed: %s", local)
	}
	exported := (&desktopApp{}).redactExportLogText(local)
	if strings.Contains(exported, "Fixture User") || strings.Contains(exported, "203.0.113.27") || !strings.Contains(exported, "password=[redacted]") {
		t.Fatalf("export redaction failed: %s", exported)
	}
}

func TestExportLogRedactionConfiguredIdentityWithAddressPrefix(t *testing.T) {
	redactor := &exportLogRedactor{aliases: map[string]string{}, counts: map[string]int{}}
	redactor.identity("server", "server-private", "private.internal 密级项目")
	redactor.identity("browser", "browser-private", "198.51.100.44 私密账户")
	output := redactor.redact("server saved: private.internal 密级项目 (server-private)\nbrowser name=198.51.100.44 私密账户\n")
	for _, private := range []string{"private.internal", "密级项目", "198.51.100.44", "私密账户"} {
		if strings.Contains(output, private) {
			t.Errorf("configured identity component %q remains in export %q", private, output)
		}
	}
}

func TestExportLogRedactionKnownPathPrefixKeepsWholePathPrivate(t *testing.T) {
	redactor := &exportLogRedactor{aliases: map[string]string{}, counts: map[string]int{}}
	redactor.identity("path", `C:\Users\Review Person`)
	redactor.identity("path", `C:\Users\Review Person\Application Data`)
	redactor.identity("user", "review-user")
	input := strings.Join([]string{
		`open C:\Users\Review Person\Application Data\private-account\settings.json: permission denied`,
		`open "C:\Users\Review Person\Application Data\private-account\settings.json": permission denied`,
		`dir=C:\Users\Review Person\Application Data\private-account endpoint=203.0.113.8:8080 user=review-user: connection refused`,
	}, "\n")
	output := redactor.redact(input)
	for _, private := range []string{"Review Person", "Application Data", "private-account", "settings.json", "203.0.113.8", "review-user"} {
		if strings.Contains(output, private) {
			t.Errorf("private path or suffix %q remains in export %q", private, output)
		}
	}
	for _, diagnostic := range []string{"permission denied", "endpoint=[host-", "user=[user-1]: connection refused"} {
		if !strings.Contains(output, diagnostic) {
			t.Errorf("diagnostic %q absent from export %q", diagnostic, output)
		}
	}
}

func TestExportLogRedactionSSHHostKeyFingerprints(t *testing.T) {
	stored := "SHA256:" + strings.Repeat("A", 43)
	presented := "SHA256:" + strings.Repeat("a", 43)
	input := "host key mismatch for 203.0.113.27:22 (stored " + stored + ", presented " + presented + ")\n" +
		"host key changed while waiting for confirmation (pending " + stored + ", presented " + presented + ")\n"
	output := (&desktopApp{}).redactExportLogText(input)
	if strings.Contains(output, stored) || strings.Contains(output, presented) {
		t.Fatalf("SSH host-key fingerprint remains: %s", output)
	}
	for _, expected := range []string{"host key mismatch", "host key changed", "stored [ssh-key-1]", "pending [ssh-key-1]", "presented [ssh-key-2]"} {
		if !strings.Contains(output, expected) {
			t.Errorf("missing error detail %q in %s", expected, output)
		}
	}
	if strings.Count(output, "[ssh-key-1]") != 2 || strings.Count(output, "[ssh-key-2]") != 2 {
		t.Errorf("SSH fingerprint correlation was lost: %s", output)
	}
}
