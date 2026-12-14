// Package browserruntime binds one Browser to a Route session and a loopback
// proxy without starting WebView2. The Wails-side browser host in M39 will use
// this package for session/proxy lifecycle; tests can exercise the same path.
package browserruntime

import (
	"fmt"
	"sync"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

const DefaultDeadProxy = "127.0.0.1:1"

type SessionProvider interface {
	Acquire(key, routeID string, onStatus func(route.Status)) (*route.Session, error)
	Release(key string)
}

type Options struct {
	AllowAll      bool
	DeadProxyAddr string
	OnStatus      func(route.Status)
}

type Runtime struct {
	browser    route.Browser
	identity   browseridentity.Identity
	provider   SessionProvider
	proxy      *browserproxy.Proxy
	gate       *browserproxy.RouteGate
	session    *route.Session
	sessionKey string
	deadAddr   string
	local      bool

	mu    sync.Mutex
	err   error
	state string
}

func Start(browser route.Browser, provider SessionProvider, opts Options) (*Runtime, error) {
	if err := browser.ValidateShape(); err != nil {
		return nil, err
	}
	local := browser.RouteID == "" || browser.ID == browseridentity.LocalID
	rt := &Runtime{
		browser:  browser,
		identity: browseridentity.For(browser.ID, browser.RouteID),
		provider: provider,
		local:    local,
		state:    string(route.StateIdle),
	}
	if local {
		rt.deadAddr = opts.DeadProxyAddr
		if rt.deadAddr == "" {
			rt.deadAddr = DefaultDeadProxy
		}
		rt.state = string(route.StateReady)
		return rt, nil
	}
	if provider == nil {
		return nil, fmt.Errorf("browser route provider is unavailable")
	}
	proxy, err := browserproxy.StartWithOptions(nil, opts.AllowAll)
	if err != nil {
		return nil, err
	}
	rt.proxy = proxy
	rt.gate, err = browserproxy.NewRouteGate(proxy.Addr())
	if err != nil {
		proxy.Close()
		return nil, err
	}
	rt.sessionKey = "brw:" + browser.ID
	session, err := provider.Acquire(rt.sessionKey, browser.RouteID, func(status route.Status) {
		rt.setStatus(status)
		if opts.OnStatus != nil {
			opts.OnStatus(status)
		}
	})
	if err != nil {
		rt.gate.Close()
		proxy.Close()
		return nil, err
	}
	rt.session = session
	proxy.SetDialer(session)
	rt.setStatus(session.Status())
	return rt, nil
}

func (r *Runtime) Browser() route.Browser             { return r.browser }
func (r *Runtime) Identity() browseridentity.Identity { return r.identity }
func (r *Runtime) LocalOnly() bool                    { return r.local }
func (r *Runtime) Session() *route.Session            { return r.session }
func (r *Runtime) SessionKey() string                 { return r.sessionKey }

// ProxyAddr is the loopback proxy WebView2 should use. Local-only browsers get
// a dead proxy so external HTTP/WebSocket traffic cannot escape.
func (r *Runtime) ProxyAddr() string {
	if r.local {
		return r.deadAddr
	}
	if r.gate == nil {
		return DefaultDeadProxy
	}
	return r.gate.Addr()
}

func (r *Runtime) SetHosts(hosts []string) {
	if r.proxy != nil {
		r.proxy.SetHosts(hosts)
	}
}

// SetAllowAll applies the browser's domain whitelist switch to the live proxy.
func (r *Runtime) SetAllowAll(allow bool) {
	if r.proxy != nil {
		r.proxy.SetAllowAll(allow)
	}
}

func (r *Runtime) AllowOnce(host string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.proxy != nil && r.state == string(route.StateReady) {
		r.proxy.AllowOnce(host)
	}
}

func (r *Runtime) ClearOnce() {
	if r.proxy != nil {
		r.proxy.ClearOnce()
	}
}

func (r *Runtime) Status() route.Status {
	if r.session != nil {
		return r.session.Status()
	}
	r.mu.Lock()
	state := r.state
	errText := ""
	if r.err != nil {
		errText = r.err.Error()
	}
	r.mu.Unlock()
	return route.Status{SessionKey: r.sessionKey, State: state, Error: errText}
}

func (r *Runtime) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *Runtime) Retry() {
	if r.session != nil {
		r.session.Retry()
	}
}

func (r *Runtime) Stop() {
	if r.gate != nil {
		r.gate.Close()
	}
	if r.session != nil && r.provider != nil {
		r.provider.Release(r.sessionKey)
	}
	if r.proxy != nil {
		r.proxy.Close()
	}
	r.mu.Lock()
	r.state = string(route.StateStopped)
	r.mu.Unlock()
}

func (r *Runtime) setStatus(status route.Status) {
	// Close live browser connections before notifying the manager. A busy
	// window startup or UI lock cannot postpone the route's cutoff.
	r.mu.Lock()
	defer r.mu.Unlock()
	ready := status.State == string(route.StateReady)
	if r.proxy != nil {
		r.proxy.SetConnected(ready)
		if !ready {
			r.proxy.ClearOnce()
		}
	}
	if r.gate != nil {
		r.gate.SetConnected(ready)
	}
	r.state = status.State
	if status.Error != "" {
		r.err = fmt.Errorf("%s", status.Error)
	} else if status.State == string(route.StateReady) || status.State == string(route.StateStopped) {
		r.err = nil
	}
}
