package route

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"golang.org/x/crypto/ssh"
)

func startRouteReplyProxy(t *testing.T, code byte, closeAfterGreeting bool) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		greeting := make([]byte, 2)
		if _, err := io.ReadFull(conn, greeting); err != nil {
			return
		}
		methods := make([]byte, int(greeting[1]))
		if _, err := io.ReadFull(conn, methods); err != nil {
			return
		}
		if closeAfterGreeting {
			return
		}
		_, _ = conn.Write([]byte{0x05, 0x00})
		head := make([]byte, 4)
		if _, err := io.ReadFull(conn, head); err != nil {
			return
		}
		switch head[3] {
		case 0x01:
			_, _ = io.CopyN(io.Discard, conn, 4+2)
		case 0x04:
			_, _ = io.CopyN(io.Discard, conn, 16+2)
		case 0x03:
			length := make([]byte, 1)
			if _, err := io.ReadFull(conn, length); err == nil {
				_, _ = io.CopyN(io.Discard, conn, int64(length[0])+2)
			}
		}
		_, _ = conn.Write([]byte{0x05, code, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	}()
	return listener.Addr().String()
}

func newTargetReplySession(t *testing.T, addresses ...string) *Session {
	t.Helper()
	var hops []HopConfig
	for _, address := range addresses {
		hops = append(hops, HopConfig{Kind: HopProxy, Name: address, Address: address})
	}
	session, err := NewSession(SessionConfig{
		Key: "target-reply", RouteID: "route-test",
		Hops: hops,
		HostKey: func(HostKeyWaiter, string, string) ssh.HostKeyCallback {
			return func(string, net.Addr, ssh.PublicKey) error { return nil }
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	session.setState(StateReady, nil)
	for _, hop := range session.hops {
		hop.setState(HopReady, nil)
	}
	return session
}

// A destination-level SOCKS5 reply must not degrade the whole route. The proxy
// answered, so it is healthy; only that connection fails.
func TestSOCKS5TargetReplyKeepsRouteReady(t *testing.T) {
	for _, code := range []byte{0x02, 0x03, 0x05} {
		session := newTargetReplySession(t, startRouteReplyProxy(t, code, false))
		_, err := session.DialContext(context.Background(), "tcp", "example.test:443")
		if err == nil {
			t.Fatalf("code 0x%02x: expected an error", code)
		}
		var reply *chain.SOCKS5ReplyError
		if !errors.As(err, &reply) {
			t.Fatalf("code 0x%02x: error = %v", code, err)
		}
		if state := session.Status().State; state != string(StateReady) {
			t.Fatalf("code 0x%02x: route state = %s, want ready", code, state)
		}
	}
}

// A broken handshake still describes proxy health and must degrade the route.
func TestSOCKS5HandshakeFailureDegrades(t *testing.T) {
	session := newTargetReplySession(t, startRouteReplyProxy(t, 0x00, true))
	_, err := session.DialContext(context.Background(), "tcp", "example.test:443")
	if err == nil {
		t.Fatal("expected an error")
	}
	var reply *chain.SOCKS5ReplyError
	if errors.As(err, &reply) {
		t.Fatalf("handshake EOF was reported as a target reply: %v", err)
	}
	if state := session.Status().State; state != string(StateDegraded) {
		t.Fatalf("route state = %s, want degraded", state)
	}
}

func TestUpstreamSOCKS5ReplyDegradesRoute(t *testing.T) {
	session := newTargetReplySession(t, startRouteReplyProxy(t, 0x02, false), "exit.test:1080")
	_, err := session.DialContext(context.Background(), "tcp", "example.test:443")
	var hop *HopError
	var reply *chain.SOCKS5ReplyError
	if !errors.As(err, &hop) || hop.Index != 0 || !errors.As(err, &reply) {
		t.Fatalf("error = %v, want the upstream hop's SOCKS5 reply", err)
	}
	status := session.Status()
	if status.State != string(StateDegraded) || status.Hops[1].State != string(HopDegraded) {
		t.Fatalf("status = %+v, want degraded exit", status)
	}
}
