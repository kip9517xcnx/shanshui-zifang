// Package httpproxy provides a loopback HTTP proxy for one SSH tunnel.
//
// The proxy accepts connections on a caller-supplied listener and handles the
// two HTTP proxy request forms used by browsers: CONNECT tunnels and
// absolute-form HTTP requests. Every outbound connection goes through the
// supplied Dialer, normally an SSH-backed dialer; the proxy never falls back to
// a direct connection. Every destination host must be approved by the Allow
// callback, and a nil callback denies all destinations.
package httpproxy

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultDialTimeout    = 30 * time.Second
	readHeaderTimeout     = 10 * time.Second
	responseHeaderTimeout = 30 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	idleConnTimeout       = 90 * time.Second
	serverIdleTimeout     = 60 * time.Second
)

var (
	errNilListener    = errors.New("httpproxy: listener is nil")
	errAlreadyServing = errors.New("httpproxy: proxy is already serving")
	errClosed         = errors.New("httpproxy: proxy is closed")
	errNoDialer       = errors.New("httpproxy: dialer is nil")
)

// hopByHopHeaders are never forwarded by a proxy (RFC 9110, section 7.6.1).
// Proxy-Authorization is included so proxy credentials cannot leak to the
// destination.
var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

// Dialer is the minimal outbound dial capability the proxy needs. net.Dialer
// and SSH-backed dialers both satisfy it.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Options configures a Proxy.
type Options struct {
	// Dialer opens every outbound connection. When nil, every request is
	// refused with 502 Bad Gateway.
	Dialer Dialer

	// Allow reports whether the destination host may be reached. The host is
	// passed without a port. When nil, every destination is denied with 403
	// Forbidden.
	Allow func(host string) bool

	// Username and Password enable HTTP basic proxy authentication when
	// Username is not empty. Clients must send Proxy-Authorization; requests
	// without valid credentials are refused with 407 Proxy Authentication
	// Required.
	Username string
	Password string

	// DialTimeout bounds a single outbound dial. Zero means 30 seconds.
	DialTimeout time.Duration
}

// Proxy is a loopback HTTP proxy for one SSH tunnel. Create it with New, serve
// it on a caller-supplied listener, and release it with Close.
type Proxy struct {
	opts        Options
	dialTimeout time.Duration
	transport   *http.Transport
	server      *http.Server
	ctx         context.Context
	cancel      context.CancelFunc

	mu       sync.Mutex
	cond     *sync.Cond
	listener net.Listener
	closed   bool
	conns    map[net.Conn]struct{}
}

// New returns a proxy configured with opts. The proxy does not listen until
// Serve is called.
func New(opts Options) *Proxy {
	p := &Proxy{
		opts:        opts,
		dialTimeout: opts.DialTimeout,
		conns:       make(map[net.Conn]struct{}),
	}
	if p.dialTimeout <= 0 {
		p.dialTimeout = defaultDialTimeout
	}
	p.cond = sync.NewCond(&p.mu)
	p.ctx, p.cancel = context.WithCancel(context.Background())
	p.transport = &http.Transport{
		DialContext:            p.dialContext,
		DisableCompression:     true,
		ForceAttemptHTTP2:      false,
		MaxIdleConns:           32,
		IdleConnTimeout:        idleConnTimeout,
		TLSHandshakeTimeout:    tlsHandshakeTimeout,
		ResponseHeaderTimeout:  responseHeaderTimeout,
		ExpectContinueTimeout:  time.Second,
		MaxResponseHeaderBytes: 1 << 20,
	}
	p.server = &http.Server{
		Handler:           http.HandlerFunc(p.handle),
		ReadHeaderTimeout: readHeaderTimeout,
		IdleTimeout:       serverIdleTimeout,
	}
	return p
}

// Serve accepts proxy clients on listener and blocks until Close is called or
// the listener fails. A Proxy serves at most one listener; Serve returns nil
// after Close.
func (p *Proxy) Serve(listener net.Listener) error {
	if listener == nil {
		return errNilListener
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return errClosed
	}
	if p.listener != nil {
		p.mu.Unlock()
		return errAlreadyServing
	}
	p.listener = listener
	p.mu.Unlock()

	err := p.server.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Close stops the listener, closes every active tunnel, and waits for their
// copy loops to finish. It is safe to call Close more than once.
func (p *Proxy) Close() error {
	p.mu.Lock()
	if p.closed {
		for len(p.conns) > 0 {
			p.cond.Wait()
		}
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	conns := make([]net.Conn, 0, len(p.conns))
	for conn := range p.conns {
		conns = append(conns, conn)
	}
	p.mu.Unlock()

	// Cancel in-flight dials and forwarded requests, then close the listener
	// and the HTTP connections the server still tracks.
	p.cancel()
	err := p.server.Close()
	p.transport.CloseIdleConnections()

	// Hijacked CONNECT tunnels are no longer tracked by http.Server, so close
	// them explicitly to unblock their copy loops.
	for _, conn := range conns {
		_ = conn.Close()
	}

	p.mu.Lock()
	for len(p.conns) > 0 {
		p.cond.Wait()
	}
	p.mu.Unlock()

	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Addr is the listener address the proxy serves on, or nil before Serve.
func (p *Proxy) Addr() net.Addr {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.listener == nil {
		return nil
	}
	return p.listener.Addr()
}

func (p *Proxy) handle(w http.ResponseWriter, r *http.Request) {
	if !p.authorized(r) {
		w.Header().Set("Proxy-Authenticate", `Basic realm="httpproxy"`)
		http.Error(w, "proxy authentication required", http.StatusProxyAuthRequired)
		return
	}
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleForward(w, r)
}

func (p *Proxy) authorized(r *http.Request) bool {
	if p.opts.Username == "" {
		return true
	}
	scheme, value, ok := strings.Cut(strings.TrimSpace(r.Header.Get("Proxy-Authorization")), " ")
	if !ok || !strings.EqualFold(scheme, "Basic") {
		return false
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
	if err != nil {
		return false
	}
	username, password, ok := strings.Cut(string(decoded), ":")
	if !ok {
		return false
	}
	userOK := subtle.ConstantTimeCompare([]byte(username), []byte(p.opts.Username)) == 1
	passOK := subtle.ConstantTimeCompare([]byte(password), []byte(p.opts.Password)) == 1
	return userOK && passOK
}

func (p *Proxy) allowed(host string) bool {
	if p.opts.Allow == nil {
		return false
	}
	return p.opts.Allow(host)
}

// handleConnect tunnels an opaque CONNECT stream. The destination address is
// handed to the Dialer verbatim, so no DNS lookup happens locally.
func (p *Proxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target, host, ok := connectTarget(r)
	if !ok {
		http.Error(w, "invalid CONNECT target", http.StatusBadRequest)
		return
	}
	if !p.allowed(host) {
		http.Error(w, "destination not allowed", http.StatusForbidden)
		return
	}

	ctx, cancel := p.requestContext(r)
	defer cancel()
	remote, err := p.dial(ctx, "tcp", target)
	if err != nil {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}

	hijacker, ok := w.(http.Hijacker)
	if !ok {
		_ = remote.Close()
		http.Error(w, "connection hijacking is unavailable", http.StatusInternalServerError)
		return
	}
	client, buffered, err := hijacker.Hijack()
	if err != nil {
		_ = remote.Close()
		return
	}
	// The server may have left header read deadlines on the connection.
	_ = client.SetDeadline(time.Time{})

	if !p.trackTunnel(client, remote) {
		_ = client.Close()
		_ = remote.Close()
		return
	}
	defer func() {
		_ = client.Close()
		_ = remote.Close()
		p.untrackConn(client)
		p.untrackConn(remote)
	}()

	if _, err := buffered.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err := buffered.Flush(); err != nil {
		return
	}

	done := make(chan struct{}, 2)
	go func() {
		// Read through the buffered reader so bytes the server read ahead are
		// not lost.
		_, _ = io.Copy(remote, buffered)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(client, remote)
		done <- struct{}{}
	}()
	<-done
	// One direction ended; close both sides so the other copy cannot block on
	// a half-open connection.
	_ = client.Close()
	_ = remote.Close()
	<-done
}

// handleForward forwards one absolute-form HTTP request through the Dialer.
func (p *Proxy) handleForward(w http.ResponseWriter, r *http.Request) {
	if !r.URL.IsAbs() {
		http.Error(w, "absolute-form request URI required", http.StatusBadRequest)
		return
	}
	scheme := strings.ToLower(r.URL.Scheme)
	if scheme != "http" && scheme != "https" {
		http.Error(w, "unsupported proxy scheme", http.StatusBadRequest)
		return
	}
	host := r.URL.Hostname()
	if host == "" {
		http.Error(w, "missing destination host", http.StatusBadRequest)
		return
	}
	if !p.allowed(host) {
		http.Error(w, "destination not allowed", http.StatusForbidden)
		return
	}

	ctx, cancel := p.requestContext(r)
	defer cancel()
	out := r.Clone(ctx)
	out.RequestURI = ""
	out.Close = false
	removeHopByHopHeaders(out.Header)

	response, err := p.transport.RoundTrip(out)
	if err != nil {
		http.Error(w, "bad gateway", http.StatusBadGateway)
		return
	}
	defer response.Body.Close()
	removeHopByHopHeaders(response.Header)
	copyHeaders(w.Header(), response.Header)
	w.WriteHeader(response.StatusCode)
	_, _ = io.Copy(w, response.Body)
}

func (p *Proxy) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return p.dial(ctx, network, address)
}

func (p *Proxy) dial(ctx context.Context, network, address string) (net.Conn, error) {
	dialer := p.opts.Dialer
	if dialer == nil {
		return nil, errNoDialer
	}
	ctx, cancel := context.WithTimeout(ctx, p.dialTimeout)
	defer cancel()
	return dialer.DialContext(ctx, network, address)
}

// requestContext ties one request to both the client connection and the proxy
// lifetime, so Close also aborts in-flight dials and forwards.
func (p *Proxy) requestContext(r *http.Request) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(p.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

// connectTarget validates the authority-form target of a CONNECT request and
// returns it together with its port-less host.
func connectTarget(r *http.Request) (target, host string, ok bool) {
	target = r.Host
	if target == "" {
		target = r.URL.Host
	}
	host, port, err := net.SplitHostPort(target)
	if err != nil || host == "" {
		return "", "", false
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return "", "", false
	}
	return target, host, true
}

func removeHopByHopHeaders(h http.Header) {
	for _, token := range connectionHeaderTokens(h) {
		h.Del(token)
	}
	for _, name := range hopByHopHeaders {
		h.Del(name)
	}
}

func connectionHeaderTokens(h http.Header) []string {
	var tokens []string
	for _, value := range h.Values("Connection") {
		for _, token := range strings.Split(value, ",") {
			if token = strings.TrimSpace(token); token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	return tokens
}

func copyHeaders(dst, src http.Header) {
	for name, values := range src {
		for _, value := range values {
			dst.Add(name, value)
		}
	}
}

// trackTunnel registers connected tunnel ends so Close can close them. It
// reports false when the proxy has already shut down; the caller must then
// close the connections itself.
func (p *Proxy) trackTunnel(conns ...net.Conn) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return false
	}
	for _, conn := range conns {
		p.conns[conn] = struct{}{}
	}
	return true
}

func (p *Proxy) untrackConn(conn net.Conn) {
	p.mu.Lock()
	delete(p.conns, conn)
	if len(p.conns) == 0 {
		p.cond.Broadcast()
	}
	p.mu.Unlock()
}
