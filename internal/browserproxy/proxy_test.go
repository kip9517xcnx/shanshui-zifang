package browserproxy

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
)

func TestAllowList(t *testing.T) {
	list := NewAllowList(false)
	list.SetHosts([]string{"www.example.com", "192.168.1.5", "bad//host"})
	for _, host := range []string{"www.example.com", "a.www.example.com", "192.168.1.5"} {
		if !list.Allows(host) {
			t.Fatalf("%q should be allowed", host)
		}
	}
	for _, host := range []string{"example.com", "cdn.example.com", "192.168.1.6", "other.test"} {
		if list.Allows(host) {
			t.Fatalf("%q should be denied", host)
		}
	}
	list.SetHosts(nil)
	if list.Allows("www.example.com") {
		t.Fatal("cleared whitelist still allows hosts")
	}
	if !NewAllowList(true).Allows("anything.test") {
		t.Fatal("allowAll list denied a host")
	}
}

func TestAllowOnce(t *testing.T) {
	list := NewAllowList(false)
	if list.Allows("once.test") {
		t.Fatal("unknown host should be denied")
	}
	list.AllowOnce("once.test")
	if !list.Allows("once.test") {
		t.Fatal("allow-once host was not allowed")
	}
	if list.Allows("once.test") {
		t.Fatal("allow-once token was not consumed")
	}
	list.AllowOnce("once.test")
	list.ClearOnce()
	if list.Allows("once.test") {
		t.Fatal("cleared allow-once token still allowed")
	}
	list.mu.Lock()
	list.once["expired.test"] = time.Now().Add(-time.Second)
	list.mu.Unlock()
	if list.Allows("expired.test") {
		t.Fatal("expired allow-once token was allowed")
	}
}

func TestDialerFailsClosedWhenNoSession(t *testing.T) {
	dialer := NewDialer()
	if _, err := dialer.DialContext(context.Background(), "tcp", "127.0.0.1:1"); err == nil ||
		!strings.Contains(err.Error(), "not ready") {
		t.Fatalf("offline dialer error = %v", err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			_ = conn.Close()
		}
	}()
	dialer.Set(chain.Direct{})
	conn, err := dialer.DialContext(context.Background(), "tcp", listener.Addr().String())
	if err != nil {
		t.Fatalf("online dialer: %v", err)
	}
	_ = conn.Close()
}

type fixedDialer struct {
	addr string
}

func (d fixedDialer) DialContext(ctx context.Context, network, _ string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, network, d.addr)
}

func proxyConnectStatus(t *testing.T, proxyAddr, target string) string {
	t.Helper()
	conn, err := net.Dial("tcp", proxyAddr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(line)
}

func TestProxyAllowOnceConnects(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	proxy, err := StartWithOptions(fixedDialer{addr: upstream.Addr().String()}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()

	if got := proxyConnectStatus(t, proxy.Addr(), "once.test:443"); !strings.Contains(got, "403") {
		t.Fatalf("unlisted CONNECT status = %q", got)
	}
	proxy.AllowOnce("once.test")
	if got := proxyConnectStatus(t, proxy.Addr(), "once.test:443"); !strings.Contains(got, "200") {
		t.Fatalf("allow-once CONNECT status = %q", got)
	}
	if got := proxyConnectStatus(t, proxy.Addr(), "once.test:443"); !strings.Contains(got, "403") {
		t.Fatalf("consumed allow-once CONNECT status = %q", got)
	}
}

func TestProxyFailsClosedWithoutDialer(t *testing.T) {
	proxy, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.AllowOnce("once.test")
	status := proxyConnectStatus(t, proxy.Addr(), "once.test:443")
	if strings.Contains(status, "200") {
		t.Fatalf("proxy without a session connected: %q", status)
	}
}

func TestProxySetDialerRecovers(t *testing.T) {
	upstream, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer upstream.Close()
	go func() {
		for {
			conn, err := upstream.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	proxy, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.AllowOnce("once.test")
	if status := proxyConnectStatus(t, proxy.Addr(), "once.test:443"); strings.Contains(status, "200") {
		t.Fatalf("proxy without a session connected: %q", status)
	}
	proxy.SetDialer(fixedDialer{addr: upstream.Addr().String()})
	proxy.AllowOnce("once.test")
	if status := proxyConnectStatus(t, proxy.Addr(), "once.test:443"); !strings.Contains(status, "200") {
		t.Fatalf("proxy did not recover after SetDialer: %q", status)
	}
}

func TestOfflineRevokesIdleUpstreamHTTPConnections(t *testing.T) {
	idle := make(chan struct{}, 3)
	closed := make(chan struct{}, 3)
	origin := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "response")
	}))
	origin.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		switch state {
		case http.StateIdle:
			idle <- struct{}{}
		case http.StateClosed:
			closed <- struct{}{}
		}
	}
	origin.Start()
	defer origin.Close()
	proxy, err := StartWithOptions(fixedDialer{addr: origin.Listener.Addr().String()}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxy.SetHosts([]string{"offline.test"})
	transport := &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: proxy.Addr()})}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 2 * time.Second}
	fetch := func(want int) {
		t.Helper()
		response, err := client.Get("http://offline.test/document")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if _, err := io.Copy(io.Discard, response.Body); err != nil || response.StatusCode != want {
			t.Fatalf("status %d, want %d: %v", response.StatusCode, want, err)
		}
	}
	fetch(http.StatusOK)
	select {
	case <-idle:
	case <-time.After(2 * time.Second):
		t.Fatal("upstream HTTP socket never became idle")
	}
	proxy.SetConnected(false)
	select {
	case <-closed:
	case <-time.After(2 * time.Second):
		t.Fatal("offline transition left the upstream socket alive")
	}
	fetch(http.StatusBadGateway)
	proxy.SetConnected(true)
	fetch(http.StatusOK)
}

type dialFunc func(context.Context, string, string) (net.Conn, error)

func (f dialFunc) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return f(ctx, network, address)
}

func TestLateDialCannotJoinReconnectedRoute(t *testing.T) {
	started := make(chan context.Context, 1)
	finish := make(chan struct{})
	c, peer := net.Pipe()
	defer c.Close()
	defer peer.Close()
	d := NewDialer()
	d.Set(dialFunc(func(ctx context.Context, _, _ string) (net.Conn, error) {
		started <- ctx
		<-finish
		return c, nil
	}))
	done := make(chan error, 1)
	go func() {
		_, err := d.DialContext(context.Background(), "tcp", "route.test:443")
		done <- err
	}()
	inFlight := <-started
	d.setConnected(false)
	d.setConnected(true)
	select {
	case <-inFlight.Done():
	case <-time.After(2 * time.Second):
		t.Error("disconnect did not cancel an in-flight dial")
	}
	close(finish)
	if err := <-done; err == nil {
		t.Fatal("a late socket from the previous route was accepted")
	}
	if n, err := peer.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		t.Fatalf("old upstream connection still open: %d, %v", n, err)
	}
}
