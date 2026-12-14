package chain

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"
)

// startReplyProxy accepts one SOCKS5 CONNECT and answers with the given reply
// code after a successful no-auth greeting.
func startReplyProxy(t *testing.T, code byte) string {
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

func TestSOCKS5ReplyErrorCarriesCode(t *testing.T) {
	for _, code := range []byte{0x02, 0x03, 0x05} {
		proxy := &SOCKS5{ProxyAddr: startReplyProxy(t, code)}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := proxy.DialContext(ctx, "tcp", "example.test:443")
		cancel()
		if err == nil {
			t.Fatalf("code 0x%02x: expected an error", code)
		}
		var reply *SOCKS5ReplyError
		if !errors.As(err, &reply) || reply.Code != code {
			t.Fatalf("code 0x%02x: error = %v", code, err)
		}
	}
}

func TestSOCKS5HandshakeTimeout(t *testing.T) {
	for _, tc := range []struct {
		name        string
		timeout     time.Duration
		expectError bool
	}{{"too short", 30 * time.Millisecond, true}, {"sufficient", 300 * time.Millisecond, false}} {
		t.Run(tc.name, func(t *testing.T) {
			ln, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer ln.Close()
			go func() {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				greeting := make([]byte, 3)
				if _, err = io.ReadFull(conn, greeting); err != nil {
					return
				}
				time.Sleep(100 * time.Millisecond)
				_, _ = conn.Write([]byte{5, 0})
				header := make([]byte, 5)
				if _, err = io.ReadFull(conn, header); err != nil {
					return
				}
				_, _ = io.CopyN(io.Discard, conn, int64(header[4])+2)
				_, _ = conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
			}()
			p := &SOCKS5{ProxyAddr: ln.Addr().String(), HandshakeTimeout: tc.timeout}
			conn, err := p.DialContext(context.Background(), "tcp", "example.test:80")
			if conn != nil {
				conn.Close()
			}
			if (err != nil) != tc.expectError {
				t.Fatalf("timeout=%s error=%v", tc.timeout, err)
			}
		})
	}
}
