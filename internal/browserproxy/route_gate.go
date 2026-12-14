package browserproxy

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"sync"
)

// RouteGate gives one Gecko instance a stable local proxy port. Every accepted
// connection goes exclusively to the manager's fixed loopback proxy. Taking
// this instance offline tears down existing tunnels, including pooled HTTPS
// and upgraded connections, without closing another browser's route.
type RouteGate struct {
	listener net.Listener
	upstream string
	mu       sync.Mutex
	online   context.Context
	cancel   context.CancelFunc
	active   map[net.Conn]struct{}
	closed   bool
}

func NewRouteGate(upstream string) (*RouteGate, error) {
	addr, err := netip.ParseAddrPort(upstream)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return nil, errors.New("浏览器链路代理必须使用有效的本机地址")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &RouteGate{listener: listener, upstream: addr.String(), active: make(map[net.Conn]struct{})}
	go g.serve()
	return g, nil
}

func (g *RouteGate) Addr() string { return g.listener.Addr().String() }

func (g *RouteGate) SetConnected(connected bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return
	}
	if connected == (g.online != nil) {
		return
	}
	if connected {
		g.online, g.cancel = context.WithCancel(context.Background())
		return
	}
	g.cancel()
	g.online, g.cancel = nil, nil
	for c := range g.active {
		_ = c.Close()
	}
}

func (g *RouteGate) Close() {
	_ = g.listener.Close()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return
	}
	g.closed = true
	if g.cancel != nil {
		g.cancel()
	}
	g.online, g.cancel = nil, nil
	for c := range g.active {
		_ = c.Close()
	}
}

func (g *RouteGate) serve() {
	for {
		client, err := g.listener.Accept()
		if err != nil {
			return
		}
		g.mu.Lock()
		ctx := g.online
		if ctx != nil {
			g.active[client] = struct{}{}
		}
		g.mu.Unlock()
		if ctx == nil {
			_ = client.Close()
			continue
		}
		go g.forward(ctx, client)
	}
}

func (g *RouteGate) forward(generation context.Context, client net.Conn) {
	defer g.release(client)
	upstream, err := (&net.Dialer{}).DialContext(generation, "tcp", g.upstream)
	if err != nil {
		return
	}
	g.mu.Lock()
	if generation.Err() != nil {
		g.mu.Unlock()
		_ = upstream.Close()
		return
	}
	g.active[upstream] = struct{}{}
	g.mu.Unlock()
	defer g.release(upstream)
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(upstream, client)
		// Preserve the response when a client half-closes its request.
		_ = upstream.(*net.TCPConn).CloseWrite()
		close(done)
	}()
	_, _ = io.Copy(client, upstream)
	_ = client.Close()
	_ = upstream.Close()
	<-done
}

func (g *RouteGate) release(c net.Conn) {
	_ = c.Close()
	g.mu.Lock()
	delete(g.active, c)
	g.mu.Unlock()
}
