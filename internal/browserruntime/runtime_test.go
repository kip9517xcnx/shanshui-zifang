package browserruntime

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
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
		Key: "browser-test", RouteID: "r", KeepAlive: -1,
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
	session.Start(nil)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if session.Status().State == string(route.StateReady) {
			return session
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session state = %+v", session.Status())
	return nil
}

type fakeProvider struct {
	mu         sync.Mutex
	factory    func() *route.Session
	sessions   map[string]*route.Session
	acquired   int
	released   int
	acquireErr error
	statuses   map[string]func(route.Status)
}

func (p *fakeProvider) Acquire(key, routeID string, onStatus func(route.Status)) (*route.Session, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.acquired++
	if p.acquireErr != nil {
		return nil, p.acquireErr
	}
	if p.factory != nil {
		session := p.factory()
		if p.sessions == nil {
			p.sessions = map[string]*route.Session{}
		}
		p.sessions[key] = session
		if p.statuses == nil {
			p.statuses = map[string]func(route.Status){}
		}
		p.statuses[key] = onStatus
		return session, nil
	}
	return nil, fmt.Errorf("no factory")
}

func (p *fakeProvider) Release(key string) {
	p.mu.Lock()
	p.released++
	session := p.sessions[key]
	delete(p.sessions, key)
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

func proxyConnectEcho(t *testing.T, proxyAddr, target string) {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(line, "200") {
		t.Fatalf("CONNECT status = %q", strings.TrimSpace(line))
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	payload := []byte("browser-runtime-echo")
	if _, err := conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, payload) {
		t.Fatalf("echo = %q", buf)
	}
}

func TestLocalOnlyUsesDeadProxy(t *testing.T) {
	rt, err := Start(route.Browser{ID: browseridentity.LocalID, Name: "本地"}, nil, Options{DeadProxyAddr: "127.0.0.1:9"})
	if err != nil {
		t.Fatal(err)
	}
	if !rt.LocalOnly() || rt.ProxyAddr() != "127.0.0.1:9" {
		t.Fatalf("local runtime = %+v", rt)
	}
	if identity := rt.Identity(); identity.HostKey != "" || identity.DataDirKey != "default" || identity.AllowExternal {
		t.Fatalf("local identity = %+v", identity)
	}
	if rt.Status().State != string(route.StateReady) {
		t.Fatalf("local status = %+v", rt.Status())
	}
	rt.Stop()
}

func TestBrowserRouteCutoffPrecedesBlockedWindowStatus(t *testing.T) {
	echo := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(string, int) (string, error) { return echo, nil })
	provider := &fakeProvider{factory: func() *route.Session { return newProxySession(t, proxy.addr) }}
	notified, resume, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	a, err := Start(route.Browser{ID: "A", RouteID: "same"}, provider, Options{OnStatus: func(s route.Status) {
		if s.State == string(route.StateRetrying) {
			close(notified)
			<-resume
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	b, err := Start(route.Browser{ID: "B", RouteID: "same"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Stop()
	a.SetHosts([]string{"fixture.test"})
	b.SetHosts([]string{"fixture.test"})
	c, err := net.DialTimeout("tcp", a.ProxyAddr(), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(2 * time.Second))
	_, err = fmt.Fprint(c, "CONNECT fixture.test:443 HTTP/1.1\r\nHost: fixture.test:443\r\n\r\n")
	if err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(c)
	status, err := r.ReadString('\n')
	if err != nil || !strings.Contains(status, "200") {
		t.Fatal("connection failed", status, err)
	}
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	go func() {
		provider.statuses[a.SessionKey()](route.Status{State: string(route.StateRetrying)})
		close(done)
	}()
	defer func() { close(resume); <-done }()
	select {
	case <-notified:
	case <-time.After(2 * time.Second):
		t.Fatal("status callback did not run")
	}
	// Simulate a manager window busy in a long Gecko launch. Live traffic
	// must already be cut while its status callback is still blocked.
	_, _ = c.Write([]byte("offline"))
	var data [1]byte
	if _, err := r.Read(data[:]); err == nil {
		t.Fatal("live tunnel survived a route failure")
	}
	proxyConnectEcho(t, b.ProxyAddr(), "fixture.test:443")
}

func TestRouteRuntimeProxiesTraffic(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(host string, port int) (string, error) {
		if host != "once.test" || port != 443 {
			return "", fmt.Errorf("expected the unresolved fixture destination, got %s:%d", host, port)
		}
		return echoAddr, nil
	})
	provider := &fakeProvider{factory: func() *route.Session { return newProxySession(t, proxy.addr) }}
	rt, err := Start(route.Browser{ID: "brw_1", Name: "浏览器", RouteID: "r"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Stop()
	if rt.LocalOnly() {
		t.Fatal("route runtime reported local-only")
	}
	if rt.ProxyAddr() == DefaultDeadProxy || rt.SessionKey() != "brw:brw_1" {
		t.Fatalf("runtime proxy=%q key=%q", rt.ProxyAddr(), rt.SessionKey())
	}
	if identity := rt.Identity(); !identity.AllowExternal || identity.HostKey != "brw_1" || identity.DataDirKey == "default" {
		t.Fatalf("identity = %+v", identity)
	}
	rt.SetHosts([]string{"once.test"})
	proxyConnectEcho(t, rt.ProxyAddr(), "once.test:443")
}

func TestRouteReconnectDiscardsPendingProxyApproval(t *testing.T) {
	echo := newEchoServer(t)
	socks := newSOCKS5Fixture(t, func(string, int) (string, error) { return echo, nil })
	provider := &fakeProvider{factory: func() *route.Session { return newProxySession(t, socks.addr) }}
	rt, err := Start(route.Browser{ID: "one-use", RouteID: "r"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer rt.Stop()
	rt.AllowOnce("before.test")
	status := provider.statuses[rt.SessionKey()]
	status(route.Status{State: string(route.StateRetrying)})
	rt.AllowOnce("offline.test")
	status(route.Status{State: string(route.StateReady)})
	for _, host := range []string{"before.test", "offline.test"} {
		conn, err := net.DialTimeout("tcp", rt.ProxyAddr(), 2*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, err = fmt.Fprintf(conn, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", host, host)
		if err == nil {
			var line string
			line, err = bufio.NewReader(conn).ReadString('\n')
			if err == nil && !strings.Contains(line, "403") {
				t.Errorf("stale proxy approval for %s: %q", host, line)
			}
		}
		conn.Close()
		if err != nil {
			t.Fatal(err)
		}
	}
	rt.AllowOnce("fresh.test")
	proxyConnectEcho(t, rt.ProxyAddr(), "fresh.test:443")
}

func TestRouteRuntimeAcquireFailure(t *testing.T) {
	provider := &fakeProvider{acquireErr: fmt.Errorf("route missing")}
	if _, err := Start(route.Browser{ID: "brw_1", RouteID: "missing"}, provider, Options{}); err == nil {
		t.Fatal("missing route was accepted")
	}
	if acquired, _ := provider.counts(); acquired != 1 {
		t.Fatalf("acquired = %d", acquired)
	}
}

func TestBrowserIsolation(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	provider := &fakeProvider{factory: func() *route.Session { return newProxySession(t, proxy.addr) }}
	a, err := Start(route.Browser{ID: "brw_a", Name: "A", RouteID: "r"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Stop()
	b, err := Start(route.Browser{ID: "brw_b", Name: "B", RouteID: "r"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Stop()
	if a.ProxyAddr() == b.ProxyAddr() {
		t.Fatal("two browsers share a proxy listener")
	}
	if a.Identity() == b.Identity() {
		t.Fatal("two browsers share an identity")
	}
	if a.SessionKey() == b.SessionKey() {
		t.Fatal("two browsers share a session key")
	}
}

func TestStopReleasesSession(t *testing.T) {
	echoAddr := newEchoServer(t)
	proxy := newSOCKS5Fixture(t, func(_ string, _ int) (string, error) { return echoAddr, nil })
	provider := &fakeProvider{factory: func() *route.Session { return newProxySession(t, proxy.addr) }}
	rt, err := Start(route.Browser{ID: "brw_1", RouteID: "r"}, provider, Options{})
	if err != nil {
		t.Fatal(err)
	}
	rt.Stop()
	if acquired, released := provider.counts(); acquired != 1 || released != 1 {
		t.Fatalf("acquired=%d released=%d", acquired, released)
	}
}
