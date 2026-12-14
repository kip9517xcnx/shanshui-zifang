package forwardgroup

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"golang.org/x/crypto/ssh"
)

type socks5Fixture struct {
	addr string
}

func newSOCKS5Fixture(t *testing.T, mapper func(host string, port int) (string, error)) *socks5Fixture {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &socks5Fixture{addr: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go f.handle(conn, mapper)
		}
	}()
	return f
}

func (f *socks5Fixture) handle(conn net.Conn, mapper func(host string, port int) (string, error)) {
	defer conn.Close()
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	if _, err := conn.Write([]byte{0x05, 0x00}); err != nil {
		return
	}
	req := make([]byte, 4)
	if _, err := io.ReadFull(conn, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
		return
	}
	var host string
	switch req[3] {
	case 0x01:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 0x03:
		length := make([]byte, 1)
		if _, err := io.ReadFull(conn, length); err != nil {
			return
		}
		name := make([]byte, int(length[0]))
		if _, err := io.ReadFull(conn, name); err != nil {
			return
		}
		host = string(name)
	case 0x04:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(conn, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}
	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(conn, portBytes); err != nil {
		return
	}
	target, err := mapper(host, int(binary.BigEndian.Uint16(portBytes)))
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	remote, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = conn.Write([]byte{0x05, 0x05, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
		return
	}
	defer remote.Close()
	_, _ = conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
	done := make(chan struct{}, 2)
	go func() { _, _ = io.Copy(remote, conn); done <- struct{}{} }()
	go func() { _, _ = io.Copy(conn, remote); done <- struct{}{} }()
	<-done
	_ = conn.Close()
	_ = remote.Close()
	<-done
}

func newEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()
	return ln.Addr().String()
}

func splitAddr(t *testing.T, addr string) (string, int) {
	t.Helper()
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	var port int
	if _, err := fmt.Sscanf(portText, "%d", &port); err != nil {
		t.Fatal(err)
	}
	return host, port
}

func newProxySession(t *testing.T, proxyAddr string) *route.Session {
	t.Helper()
	host, port := splitAddr(t, proxyAddr)
	session, err := route.NewSession(route.SessionConfig{
		Key: "forward-test", RouteID: "test-route", KeepAlive: -1,
		Hops: []route.HopConfig{{
			Kind: route.HopProxy, ID: "pxy", Name: "代理", Address: proxyAddr,
			Proxy: route.Proxy{ID: "pxy", Name: "代理", Type: route.ProxyTypeSOCKS5, Host: host, Port: port},
		}},
		HostKey: func(route.HostKeyWaiter, string, string) ssh.HostKeyCallback {
			return func(string, net.Addr, ssh.PublicKey) error { return nil }
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func waitReady(t *testing.T, session *route.Session) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if session.Status().State == string(route.StateReady) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session state = %+v", session.Status())
}

type fakeProvider struct {
	mu       sync.Mutex
	session  *route.Session
	acquired int
	released int
}

func (p *fakeProvider) AcquireServer(key, serverID string, onStatus func(route.Status)) (*route.Session, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.acquired++
	return p.session, nil
}

func (p *fakeProvider) Release(key string) {
	p.mu.Lock()
	p.released++
	session := p.session
	p.mu.Unlock()
	if session != nil {
		session.Stop()
	}
}

func (p *fakeProvider) counts() (int, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.acquired, p.released
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func dialLocal(t *testing.T, port int) {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	payload := []byte("forward-group-echo")
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, payload) {
		t.Fatalf("echo = %q", buf)
	}
}

func TestStartStopRule(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	session := newProxySession(t, proxy.addr)
	session.Start(nil)
	defer session.Stop()
	waitReady(t, session)
	provider := &fakeProvider{session: session}
	manager := New(provider)
	port := freePort(t)
	if err := manager.SetRules([]route.ForwardRule{{
		ID: "f1", Name: "转发一", ServerID: "srv", LocalPort: port,
		RemoteHost: "target.internal", RemotePort: 80,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f1"); err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll()
	dialLocal(t, port)
	statuses := manager.Statuses()
	if len(statuses) != 1 || !statuses[0].Running || statuses[0].Origin != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatalf("statuses = %+v", statuses)
	}
	origins := manager.RunningOrigins("srv")
	if len(origins) != 2 || origins[0] != fmt.Sprintf("http://127.0.0.1:%d", port) {
		t.Fatalf("origins = %#v", origins)
	}
	if err := manager.Stop("f1"); err != nil {
		t.Fatal(err)
	}
	acquired, released := provider.counts()
	if acquired != 1 || released != 1 {
		t.Fatalf("provider acquired=%d released=%d", acquired, released)
	}
	if statuses := manager.Statuses(); len(statuses) != 1 || statuses[0].Running {
		t.Fatalf("stopped statuses = %+v", statuses)
	}
}

func TestTwoRulesShareSession(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	session := newProxySession(t, proxy.addr)
	session.Start(nil)
	defer session.Stop()
	waitReady(t, session)
	provider := &fakeProvider{session: session}
	manager := New(provider)
	port1 := freePort(t)
	port2 := freePort(t)
	for port2 == port1 {
		port2 = freePort(t)
	}
	if err := manager.SetRules([]route.ForwardRule{
		{ID: "f1", ServerID: "srv", LocalPort: port1, RemoteHost: "a", RemotePort: 80},
		{ID: "f2", ServerID: "srv", LocalPort: port2, RemoteHost: "b", RemotePort: 80},
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f1"); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f2"); err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll()
	dialLocal(t, port1)
	dialLocal(t, port2)
	if acquired, _ := provider.counts(); acquired != 1 {
		t.Fatalf("acquired = %d", acquired)
	}
	if err := manager.Stop("f1"); err != nil {
		t.Fatal(err)
	}
	if _, released := provider.counts(); released != 0 {
		t.Fatalf("released after first stop = %d", released)
	}
	dialLocal(t, port2)
	if err := manager.Stop("f2"); err != nil {
		t.Fatal(err)
	}
	if _, released := provider.counts(); released != 1 {
		t.Fatalf("released after last stop = %d", released)
	}
}

func TestPortConflict(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	session := newProxySession(t, proxy.addr)
	session.Start(nil)
	defer session.Stop()
	waitReady(t, session)
	manager := New(&fakeProvider{session: session})
	port := freePort(t)
	if err := manager.SetRules([]route.ForwardRule{
		{ID: "f1", ServerID: "srv", LocalPort: port, RemoteHost: "a", RemotePort: 80},
		{ID: "f2", ServerID: "srv2", LocalPort: port, RemoteHost: "b", RemotePort: 80},
	}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f1"); err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll()
	if err := manager.Start("f2"); err == nil {
		t.Fatal("duplicate local port was accepted")
	}
	dialLocal(t, port)
}

func TestAutoStart(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	session := newProxySession(t, proxy.addr)
	session.Start(nil)
	defer session.Stop()
	waitReady(t, session)
	manager := New(&fakeProvider{session: session})
	port := freePort(t)
	if err := manager.SetRules([]route.ForwardRule{{
		ID: "auto", ServerID: "srv", LocalPort: port, RemoteHost: "a", RemotePort: 80, AutoStart: true,
	}}); err != nil {
		t.Fatal(err)
	}
	if errs := manager.AutoStart(); len(errs) != 0 {
		t.Fatalf("AutoStart errors = %v", errs)
	}
	defer manager.StopAll()
	dialLocal(t, port)
}

func TestStartWithoutProviderFails(t *testing.T) {
	manager := New(nil)
	port := freePort(t)
	if err := manager.SetRules([]route.ForwardRule{{ID: "f1", ServerID: "srv", LocalPort: port, RemoteHost: "a", RemotePort: 80}}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f1"); err == nil {
		t.Fatal("Start without a provider succeeded")
	}
}

func TestSessionNotReadyFailsClosed(t *testing.T) {
	session := newProxySession(t, "127.0.0.1:1") // never started
	provider := &fakeProvider{session: session}
	manager := New(provider)
	port := freePort(t)
	if err := manager.SetRules([]route.ForwardRule{{
		ID: "f1", ServerID: "srv", LocalPort: port, RemoteHost: "target", RemotePort: 80,
	}}); err != nil {
		t.Fatal(err)
	}
	if err := manager.Start("f1"); err != nil {
		t.Fatal(err)
	}
	defer manager.StopAll()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 1)
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("forward without a ready route accepted traffic")
	}
}
