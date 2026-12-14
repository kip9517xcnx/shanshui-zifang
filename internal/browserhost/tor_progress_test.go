//go:build windows

package browserhost

import (
	"strings"
	"testing"
)

func TestTorBootstrapLoadingMessage(t *testing.T) {
	w := &TunnelWindow{starting: true, status: "tor-connecting:42"}
	title, message, spinning := w.homeProgress()
	if title != "正在连接 Tor" || !strings.Contains(message, "42%") || !spinning {
		t.Fatalf("%q %q %t", title, message, spinning)
	}
	if label := tunnelStatusLabel(w.status); !strings.Contains(label, "42%") {
		t.Fatal(label)
	}
}
