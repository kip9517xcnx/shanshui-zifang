package torruntime

import (
	"context"
	"errors"
	"net"
	"net/textproto"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cretz/bine/control"
)

// Exercise a GETINFO that is still blocked when the bootstrap deadline closes its socket.
func TestBootstrapTimeoutKeepsLastPhase(t *testing.T) {
	for _, tc := range []struct{ warning, message string }{
		{"TLS connection closed", "TLS 连接已关闭"},
		{"unexpected eof while reading", "读取数据时连接意外中断"},
		{"unspecified warning", "unspecified warning"},
	} {
		t.Run(tc.warning, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				progress, err := bootstrapWithWarning(t, tc.warning, false)
				if err == nil || !strings.Contains(err.Error(), "Tor 建立线路超时") || !strings.Contains(err.Error(), "10%") || !strings.Contains(err.Error(), progress) {
					t.Fatalf("phase %q, error %v", progress, err)
				}
				if !strings.Contains(progress, "已连接中继") || !strings.Contains(progress, tc.message) || !strings.Contains(progress, tc.warning) {
					t.Fatalf("missing phase or warning: %q", progress)
				}
			})
		})
	}
}

func TestBootstrapCancelAfterWarning(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, err := bootstrapWithWarning(t, "unexpected eof while reading", true)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancellation reported as an error: %v", err)
		}
	})
}

func bootstrapWithWarning(t *testing.T, warning string, cancelOnProgress bool) (string, error) {
	local, peer := net.Pipe()
	defer peer.Close()
	defer local.Close()
	c := &Client{socket: local, controller: control.NewConn(textproto.NewConn(local)), done: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 1100*time.Millisecond)
	defer cancel()
	// With an injected controller the test owns the socket cancellation.
	stop := context.AfterFunc(ctx, func() { local.Close() })
	defer stop()
	go func() {
		server := textproto.NewConn(peer)
		defer server.Close()
		if _, err := server.ReadLine(); err != nil {
			return
		}
		server.PrintfLine("250-status/bootstrap-phase=WARN BOOTSTRAP PROGRESS=10 TAG=conn_done SUMMARY=\"Connected to a relay\" WARNING=%q REASON=TLS_ERROR", warning)
		server.PrintfLine("250-status/circuit-established=0")
		server.PrintfLine("250-net/listeners/socks=\"127.0.0.1:9000\"")
		server.PrintfLine("250 OK")
		server.ReadLine()
		<-ctx.Done()
	}()
	progress := ""
	err := c.bootstrap(ctx, func(p int, detail string) {
		if p == 10 {
			progress = detail
			if cancelOnProgress {
				cancel()
			}
		}
	})
	return progress, err
}
