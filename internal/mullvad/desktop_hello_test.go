package mullvad

import (
	"strings"
	"testing"
)

func TestDesktopHelloRequiresExplicitWindowIdentity(t *testing.T) {
	hello, hwnd, err := decodeDesktopHello([]byte(`{"type":"desktop.hello","pid":21,"handle":"0x1a","context":"first-tab"}`))
	if err != nil || hwnd != 26 || hello.PID != 21 || hello.Context != "first-tab" {
		t.Fatalf("identity: %+v, %#x, %v", hello, hwnd, err)
	}
	for _, tc := range []struct{ message, reason string }{
		{`{"method":"log.entryAdded","params":{}}`, "首条消息"},
		{`{"type":"desktop.error","error":"initialization failed"}`, "initialization failed"},
		{`{"type":"desktop.hello","handle":"bad","context":"tab","pid":7}`, "窗口句柄"},
		{`{"type":"desktop.hello","handle":"0","context":"tab","pid":7}`, "窗口句柄"},
		{`{"type":"desktop.hello","handle":"12","pid":7}`, "标签标识"},
		{`{"type":"desktop.hello","handle":"12","context":"tab","pid":0}`, "进程号"},
		{`{"type":"desktop.hello","handle":"12","context":"tab","pid":4294967297}`, "进程"},
	} {
		if _, _, err := decodeDesktopHello([]byte(tc.message)); err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%s: got %v, want %s", tc.message, err, tc.reason)
		}
	}
}
