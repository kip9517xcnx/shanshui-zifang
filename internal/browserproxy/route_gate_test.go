package browserproxy

import (
	"io"
	"net"
	"testing"
	"time"
)

func TestRouteGateCutsOnlyItsOwnEstablishedConnections(t *testing.T) {
	upstream, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			c, err := upstream.Accept()
			if err != nil {
				return
			}
			go func() { defer c.Close(); _, _ = io.Copy(c, c) }()
		}
	}()
	start := func() *RouteGate {
		t.Helper()
		g, err := NewRouteGate(upstream.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(g.Close)
		return g
	}
	dial := func(g *RouteGate) net.Conn {
		t.Helper()
		c, err := net.DialTimeout("tcp", g.Addr(), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	ping := func(c net.Conn) error {
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := c.Write([]byte{'x'}); err != nil {
			return err
		}
		var reply [1]byte
		_, err := io.ReadFull(c, reply[:])
		return err
	}
	a, b := start(), start()
	if err := ping(dial(a)); err == nil {
		t.Fatal("new gate forwarded before its route was ready")
	}
	a.SetConnected(true)
	b.SetConnected(true)
	ca, cb := dial(a), dial(b)
	for _, c := range []net.Conn{ca, cb} {
		if err := ping(c); err != nil {
			t.Fatal(err)
		}
	}
	a.SetConnected(false)
	if err := ping(ca); err == nil {
		t.Fatal("established connection survived disconnect")
	}
	if err := ping(dial(a)); err == nil {
		t.Fatal("disconnected browser reopened a connection")
	}
	if err := ping(cb); err != nil {
		t.Fatal("disconnecting A interrupted B", err)
	}
	a.SetConnected(true)
	if err := ping(dial(a)); err != nil {
		t.Fatal("A could not reconnect", err)
	}
	a.Close()
	if err := ping(cb); err != nil {
		t.Fatal("closing A interrupted B", err)
	}
}
