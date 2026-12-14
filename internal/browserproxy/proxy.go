// Package browserproxy owns the per-browser loopback HTTP CONNECT proxy. It is
// deliberately independent of Wails and browserhost so the Route runtime can be
// tested without a WebView2 window.
package browserproxy

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
)

// Dialer is a stable facade over a route session. The proxy listener and the
// HTTP proxy object never need to be rebuilt when the session reconnects or is
// replaced; callers only update the dialer.
type Dialer struct {
	mu         sync.Mutex
	dialer     chain.Dialer
	generation context.Context
	cancel     context.CancelFunc
	active     map[*routedConn]struct{}
}

type routedConn struct {
	net.Conn
	owner *Dialer
}

func (c *routedConn) Close() error {
	c.owner.mu.Lock()
	delete(c.owner.active, c)
	c.owner.mu.Unlock()
	return c.Conn.Close()
}

func NewDialer() *Dialer { return &Dialer{active: make(map[*routedConn]struct{})} }

func (d *Dialer) Set(dialer chain.Dialer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dialer = dialer
	d.resetLocked(dialer != nil)
}

func (d *Dialer) setConnected(ready bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	ready = ready && d.dialer != nil
	if ready != (d.generation != nil) {
		d.resetLocked(ready)
	}
}

// The HTTP transport can keep an upstream socket idle after the browser's
// connection to the proxy closes. Revoke these sockets at the same cutoff.
func (d *Dialer) resetLocked(ready bool) {
	if d.cancel != nil {
		d.cancel()
		d.generation, d.cancel = nil, nil
	}
	for c := range d.active {
		_ = c.Conn.Close()
		delete(d.active, c)
	}
	if ready {
		d.generation, d.cancel = context.WithCancel(context.Background())
	}
}

func (d *Dialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	dialer, generation := d.dialer, d.generation
	d.mu.Unlock()
	if generation == nil {
		return nil, errors.New("browser route is not ready")
	}
	dialCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(generation, cancel)
	conn, err := dialer.DialContext(dialCtx, network, address)
	stop()
	cancel()
	if err != nil {
		return nil, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if generation != d.generation || ctx.Err() != nil {
		_ = conn.Close()
		return nil, context.Canceled
	}
	c := &routedConn{Conn: conn, owner: d}
	d.active[c] = struct{}{}
	return c, nil
}

type AllowList struct {
	mu       sync.RWMutex
	allowAll bool
	rules    []browserpolicy.Rule
	once     map[string]time.Time
}

func NewAllowList(allowAll bool) *AllowList {
	return &AllowList{allowAll: allowAll, once: map[string]time.Time{}}
}

// SetAllowAll switches domain interception off (true) or back on (false).
// Protected local targets always stay outside the routed proxy.
func (a *AllowList) SetAllowAll(allow bool) {
	a.mu.Lock()
	a.allowAll = allow
	a.mu.Unlock()
}

func (a *AllowList) SetHosts(hosts []string) {
	rules := make([]browserpolicy.Rule, 0, len(hosts))
	for _, host := range browserpolicy.NormalizeValues(hosts) {
		rules = append(rules, browserpolicy.NewRule(host))
	}
	a.mu.Lock()
	a.rules = rules
	a.mu.Unlock()
}

func (a *AllowList) AllowOnce(host string) {
	host = browserpolicy.NormalizeHost(host)
	if browserpolicy.IsLocalTarget(host) {
		return
	}
	a.mu.Lock()
	if a.once == nil {
		a.once = map[string]time.Time{}
	}
	a.once[host] = time.Now().Add(60 * time.Second)
	a.mu.Unlock()
}

func (a *AllowList) ClearOnce() {
	a.mu.Lock()
	a.once = map[string]time.Time{}
	a.mu.Unlock()
}

func (a *AllowList) Allows(host string) bool {
	// Configured loopback forwards are reached under Gecko's exact-origin
	// policy. The routed proxy must never forward a protected local target.
	if browserpolicy.IsLocalTarget(host) {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.allowAll {
		return true
	}
	if browserpolicy.Allows(a.rules, host) {
		return true
	}
	normalized := browserpolicy.NormalizeHost(host)
	expiry, ok := a.once[normalized]
	if !ok {
		return false
	}
	delete(a.once, normalized)
	return time.Now().Before(expiry)
}

type Proxy struct {
	listener net.Listener
	proxy    *httpproxy.Proxy
	dialer   *Dialer
	allow    *AllowList
}

// Start starts a loopback proxy with no dialer: every connection fails closed
// until SetDialer is called with a live route session.
func Start() (*Proxy, error) {
	return StartWithOptions(nil, false)
}

func StartWithOptions(dialer chain.Dialer, allowAll bool) (*Proxy, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	facade := NewDialer()
	facade.Set(dialer)
	allow := NewAllowList(allowAll)
	proxy := &Proxy{
		listener: listener,
		proxy: httpproxy.New(httpproxy.Options{
			Dialer: facade,
			Allow:  allow.Allows,
		}),
		dialer: facade,
		allow:  allow,
	}
	go func() { _ = proxy.proxy.Serve(listener) }()
	return proxy, nil
}

// SetAllowAll switches domain interception off (true) or back on (false).
func (p *Proxy) SetAllowAll(allow bool) { p.allow.SetAllowAll(allow) }

func (p *Proxy) Addr() string {
	if p == nil || p.listener == nil {
		return ""
	}
	return p.listener.Addr().String()
}

func (p *Proxy) SetDialer(dialer chain.Dialer) { p.dialer.Set(dialer) }
func (p *Proxy) SetConnected(ready bool)       { p.dialer.setConnected(ready) }
func (p *Proxy) SetHosts(hosts []string)       { p.allow.SetHosts(hosts) }
func (p *Proxy) AllowOnce(host string)         { p.allow.AllowOnce(host) }
func (p *Proxy) ClearOnce()                    { p.allow.ClearOnce() }

func (p *Proxy) Close() {
	if p == nil {
		return
	}
	p.SetConnected(false)
	if p.proxy != nil {
		_ = p.proxy.Close()
	}
	if p.listener != nil {
		_ = p.listener.Close()
	}
}
