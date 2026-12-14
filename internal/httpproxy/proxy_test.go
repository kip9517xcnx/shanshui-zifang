package httpproxy_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
)

const testTimeout = 5 * time.Second

// recordingDialer records the addresses the proxy asks it to dial and forwards
// the actual connection to a test server.
type recordingDialer struct {
	dial func(ctx context.Context, network, address string) (net.Conn, error)

	mu        sync.Mutex
	addresses []string
}

func (d *recordingDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.addresses = append(d.addresses, address)
	d.mu.Unlock()
	if d.dial == nil {
		return nil, fmt.Errorf("recording dialer: no dial function configured for %s", address)
	}
	return d.dial(ctx, network, address)
}

func (d *recordingDialer) recordedAddresses() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.addresses...)
}

type echoServer struct {
	listener net.Listener

	mu    sync.Mutex
	conns map[net.Conn]struct{}
	wg    sync.WaitGroup
}

func newEchoServer(t *testing.T) *echoServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen echo server: %v", err)
	}
	server := &echoServer{listener: listener, conns: make(map[net.Conn]struct{})}
	server.wg.Add(1)
	go server.acceptLoop()
	t.Cleanup(server.Close)
	return server
}

func (s *echoServer) addr() string { return s.listener.Addr().String() }

func (s *echoServer) acceptLoop() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.wg.Add(1)
		go s.serve(conn)
	}
}

func (s *echoServer) serve(conn net.Conn) {
	defer s.wg.Done()
	defer conn.Close()
	s.mu.Lock()
	s.conns[conn] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
	}()
	_, _ = io.Copy(conn, conn)
}

func (s *echoServer) Close() {
	_ = s.listener.Close()
	s.mu.Lock()
	for conn := range s.conns {
		_ = conn.Close()
	}
	s.mu.Unlock()
	s.wg.Wait()
}

// startProxy serves a proxy on 127.0.0.1:0 and closes it when the test ends.
func startProxy(t *testing.T, opts httpproxy.Options) (*httpproxy.Proxy, string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen proxy: %v", err)
	}
	proxy := httpproxy.New(opts)
	serveErr := make(chan error, 1)
	go func() { serveErr <- proxy.Serve(listener) }()
	waitForProxy(t, proxy)
	t.Cleanup(func() {
		if err := proxy.Close(); err != nil {
			t.Errorf("close proxy: %v", err)
		}
		select {
		case err := <-serveErr:
			if err != nil {
				t.Errorf("serve returned: %v", err)
			}
		case <-time.After(testTimeout):
			t.Error("serve did not return after close")
		}
	})
	return proxy, listener.Addr().String()
}

func waitForProxy(t *testing.T, proxy *httpproxy.Proxy) {
	t.Helper()
	deadline := time.Now().Add(testTimeout)
	for time.Now().Before(deadline) {
		if proxy.Addr() != nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("proxy did not start serving")
}

func dialProxy(t *testing.T, addr string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	if err := conn.SetDeadline(time.Now().Add(testTimeout)); err != nil {
		_ = conn.Close()
		t.Fatalf("set proxy client deadline: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func connectRequest(target string) string {
	return fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
}

func readStatusLine(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	line, err := reader.ReadString('\n')
	if err != nil {
		t.Fatalf("read status line: %v", err)
	}
	return strings.TrimSpace(line)
}

// readStatusAndHeaders reads a status line and its header block.
func readStatusAndHeaders(t *testing.T, reader *bufio.Reader) (string, map[string]string) {
	t.Helper()
	status := readStatusLine(t, reader)
	headers := make(map[string]string)
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read response header: %v", err)
		}
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			return status, headers
		}
		name, value, ok := strings.Cut(line, ":")
		if ok {
			headers[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
		}
	}
}

func TestCONNECTEchoThroughDialer(t *testing.T) {
	echo := newEchoServer(t)
	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		var direct net.Dialer
		return direct.DialContext(ctx, "tcp", echo.addr())
	}}
	_, addr := startProxy(t, httpproxy.Options{
		Dialer: dialer,
		Allow:  func(host string) bool { return host == "allowed.example" },
	})

	conn := dialProxy(t, addr)
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, connectRequest("allowed.example:443")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	status, _ := readStatusAndHeaders(t, reader)
	if status != "HTTP/1.1 200 Connection Established" {
		t.Fatalf("CONNECT status = %q, want 200 Connection Established", status)
	}

	// The proxy must hand the unresolved authority to the Dialer.
	if got, want := dialer.recordedAddresses(), []string{"allowed.example:443"}; !slices.Equal(got, want) {
		t.Fatalf("dialer addresses = %q, want %q", got, want)
	}

	payload := []byte("shanshui:connect:echo")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write tunnel payload: %v", err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, echoed); err != nil {
		t.Fatalf("read tunnel echo: %v", err)
	}
	if !bytes.Equal(echoed, payload) {
		t.Fatalf("tunnel echo = %q, want %q", echoed, payload)
	}
}

func TestCONNECTDeniedReturnsForbidden(t *testing.T) {
	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("dialer must not be called for a denied destination")
	}}
	var mu sync.Mutex
	var checked []string
	_, addr := startProxy(t, httpproxy.Options{
		Dialer: dialer,
		Allow: func(host string) bool {
			mu.Lock()
			checked = append(checked, host)
			mu.Unlock()
			return false
		},
	})

	conn := dialProxy(t, addr)
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, connectRequest("blocked.example:443")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	status, _ := readStatusAndHeaders(t, reader)
	if !strings.HasPrefix(status, "HTTP/1.1 403") {
		t.Fatalf("CONNECT status = %q, want 403", status)
	}
	if got := dialer.recordedAddresses(); len(got) != 0 {
		t.Fatalf("dialer called for denied destination: %q", got)
	}
	mu.Lock()
	got := append([]string(nil), checked...)
	mu.Unlock()
	if !slices.Equal(got, []string{"blocked.example"}) {
		t.Fatalf("Allow hosts = %q, want [blocked.example]", got)
	}
}

func TestAbsoluteFormHTTPForwardedThroughDialer(t *testing.T) {
	var mu sync.Mutex
	var gotHost, gotURI, gotProxyConnection string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotHost = r.Host
		gotURI = r.URL.RequestURI()
		gotProxyConnection = r.Header.Get("Proxy-Connection")
		mu.Unlock()
		_, _ = io.WriteString(w, "shanshui:absolute:ok")
	}))
	t.Cleanup(backend.Close)

	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		var direct net.Dialer
		return direct.DialContext(ctx, "tcp", backend.Listener.Addr().String())
	}}
	var allowMu sync.Mutex
	var allowHosts []string
	_, addr := startProxy(t, httpproxy.Options{
		Dialer: dialer,
		Allow: func(host string) bool {
			allowMu.Lock()
			allowHosts = append(allowHosts, host)
			allowMu.Unlock()
			return host == "allowed.example"
		},
	})

	conn := dialProxy(t, addr)
	reader := bufio.NewReader(conn)
	request := "GET http://allowed.example/hello?from=proxy HTTP/1.1\r\n" +
		"Host: allowed.example\r\n" +
		"Proxy-Connection: keep-alive\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write proxy request: %v", err)
	}

	response, err := http.ReadResponse(reader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read proxy response: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read proxy response body: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("response status = %d, want 200", response.StatusCode)
	}
	if string(body) != "shanshui:absolute:ok" {
		t.Fatalf("response body = %q, want the backend payload", body)
	}

	// The transport must resolve the origin-form target to allowed.example:80
	// and route it through the Dialer.
	if got, want := dialer.recordedAddresses(), []string{"allowed.example:80"}; !slices.Equal(got, want) {
		t.Fatalf("dialer addresses = %q, want %q", got, want)
	}
	allowMu.Lock()
	hosts := append([]string(nil), allowHosts...)
	allowMu.Unlock()
	if !slices.Equal(hosts, []string{"allowed.example"}) {
		t.Fatalf("Allow hosts = %q, want [allowed.example] (hostname without port)", hosts)
	}

	mu.Lock()
	host, uri, proxyConnection := gotHost, gotURI, gotProxyConnection
	mu.Unlock()
	if host != "allowed.example" {
		t.Fatalf("origin Host = %q, want allowed.example", host)
	}
	if uri != "/hello?from=proxy" {
		t.Fatalf("origin request URI = %q, want /hello?from=proxy", uri)
	}
	if proxyConnection != "" {
		t.Fatalf("Proxy-Connection leaked to origin: %q", proxyConnection)
	}
}

func TestAbsoluteFormHTTPDeniedReturnsForbidden(t *testing.T) {
	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("dialer must not be called for a denied destination")
	}}
	_, addr := startProxy(t, httpproxy.Options{
		Dialer: dialer,
		Allow:  func(host string) bool { return false },
	})

	conn := dialProxy(t, addr)
	reader := bufio.NewReader(conn)
	request := "GET http://blocked.example/ HTTP/1.1\r\nHost: blocked.example\r\n\r\n"
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatalf("write proxy request: %v", err)
	}
	status, _ := readStatusAndHeaders(t, reader)
	if !strings.HasPrefix(status, "HTTP/1.1 403") {
		t.Fatalf("proxy status = %q, want 403", status)
	}
	if got := dialer.recordedAddresses(); len(got) != 0 {
		t.Fatalf("dialer called for denied destination: %q", got)
	}
}

func TestAllowReceivesHostWithoutPort(t *testing.T) {
	echo := newEchoServer(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "shanshui:host-check:ok")
	}))
	t.Cleanup(backend.Close)

	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		var direct net.Dialer
		switch address {
		case "connect.example:8443":
			return direct.DialContext(ctx, "tcp", echo.addr())
		case "plain.example:80":
			return direct.DialContext(ctx, "tcp", backend.Listener.Addr().String())
		default:
			return nil, fmt.Errorf("unexpected dial address %q", address)
		}
	}}
	var mu sync.Mutex
	var hosts []string
	_, addr := startProxy(t, httpproxy.Options{
		Dialer: dialer,
		Allow: func(host string) bool {
			mu.Lock()
			hosts = append(hosts, host)
			mu.Unlock()
			return host == "connect.example" || host == "plain.example"
		},
	})

	connectConn := dialProxy(t, addr)
	connectReader := bufio.NewReader(connectConn)
	if _, err := io.WriteString(connectConn, connectRequest("connect.example:8443")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	if status, _ := readStatusAndHeaders(t, connectReader); status != "HTTP/1.1 200 Connection Established" {
		t.Fatalf("CONNECT status = %q, want 200 Connection Established", status)
	}
	_ = connectConn.Close()

	httpConn := dialProxy(t, addr)
	httpReader := bufio.NewReader(httpConn)
	if _, err := io.WriteString(httpConn, "GET http://plain.example/ HTTP/1.1\r\nHost: plain.example\r\n\r\n"); err != nil {
		t.Fatalf("write proxy request: %v", err)
	}
	response, err := http.ReadResponse(httpReader, &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read proxy response: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if err != nil {
		t.Fatalf("read proxy response body: %v", err)
	}
	if string(body) != "shanshui:host-check:ok" {
		t.Fatalf("response body = %q, want the backend payload", body)
	}

	mu.Lock()
	got := append([]string(nil), hosts...)
	mu.Unlock()
	want := []string{"connect.example", "plain.example"}
	if !slices.Equal(got, want) {
		t.Fatalf("Allow hosts = %q, want %q", got, want)
	}
	for _, host := range got {
		if strings.Contains(host, ":") {
			t.Fatalf("Allow received %q, want a hostname without a port", host)
		}
	}
}

func TestNilAllowDeniesAll(t *testing.T) {
	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		return nil, errors.New("dialer must not be called for a denied destination")
	}}
	_, addr := startProxy(t, httpproxy.Options{Dialer: dialer})

	conn := dialProxy(t, addr)
	reader := bufio.NewReader(conn)
	if _, err := io.WriteString(conn, connectRequest("example.com:443")); err != nil {
		t.Fatalf("write CONNECT: %v", err)
	}
	if status, _ := readStatusAndHeaders(t, reader); !strings.HasPrefix(status, "HTTP/1.1 403") {
		t.Fatalf("CONNECT status = %q, want 403 with a nil Allow", status)
	}
	_ = conn.Close()

	conn = dialProxy(t, addr)
	reader = bufio.NewReader(conn)
	if _, err := io.WriteString(conn, "GET http://example.com/ HTTP/1.1\r\nHost: example.com\r\n\r\n"); err != nil {
		t.Fatalf("write proxy request: %v", err)
	}
	if status, _ := readStatusAndHeaders(t, reader); !strings.HasPrefix(status, "HTTP/1.1 403") {
		t.Fatalf("proxy status = %q, want 403 with a nil Allow", status)
	}
	if got := dialer.recordedAddresses(); len(got) != 0 {
		t.Fatalf("dialer called with a nil Allow: %q", got)
	}
}

func TestProxyBasicAuthentication(t *testing.T) {
	echo := newEchoServer(t)
	dialer := &recordingDialer{dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		var direct net.Dialer
		return direct.DialContext(ctx, "tcp", echo.addr())
	}}
	_, addr := startProxy(t, httpproxy.Options{
		Dialer:   dialer,
		Allow:    func(host string) bool { return host == "allowed.example" },
		Username: "proxy-user",
		Password: "proxy-pass",
	})

	sendConnect := func(authorization string) (net.Conn, *bufio.Reader, string, map[string]string) {
		t.Helper()
		conn := dialProxy(t, addr)
		reader := bufio.NewReader(conn)
		request := "CONNECT allowed.example:443 HTTP/1.1\r\nHost: allowed.example:443\r\n"
		if authorization != "" {
			request += "Proxy-Authorization: " + authorization + "\r\n"
		}
		request += "\r\n"
		if _, err := io.WriteString(conn, request); err != nil {
			t.Fatalf("write CONNECT: %v", err)
		}
		status, headers := readStatusAndHeaders(t, reader)
		return conn, reader, status, headers
	}

	conn, _, status, headers := sendConnect("")
	if !strings.HasPrefix(status, "HTTP/1.1 407") {
		t.Fatalf("unauthenticated status = %q, want 407", status)
	}
	if !strings.Contains(headers["proxy-authenticate"], "Basic") {
		t.Fatalf("Proxy-Authenticate = %q, want a Basic challenge", headers["proxy-authenticate"])
	}
	_ = conn.Close()

	wrong := "Basic " + base64.StdEncoding.EncodeToString([]byte("proxy-user:wrong-password"))
	conn, _, status, _ = sendConnect(wrong)
	if !strings.HasPrefix(status, "HTTP/1.1 407") {
		t.Fatalf("wrong-password status = %q, want 407", status)
	}
	_ = conn.Close()

	correct := "Basic " + base64.StdEncoding.EncodeToString([]byte("proxy-user:proxy-pass"))
	conn, reader, status, _ := sendConnect(correct)
	if status != "HTTP/1.1 200 Connection Established" {
		t.Fatalf("authenticated status = %q, want 200 Connection Established", status)
	}
	payload := []byte("shanshui:auth:echo")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write tunnel payload: %v", err)
	}
	echoed := make([]byte, len(payload))
	if _, err := io.ReadFull(reader, echoed); err != nil {
		t.Fatalf("read tunnel echo: %v", err)
	}
	if !bytes.Equal(echoed, payload) {
		t.Fatalf("tunnel echo = %q, want %q", echoed, payload)
	}
}
