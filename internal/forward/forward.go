package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
)

// Traffic accumulates bytes for one tunnel across forwarders and reconnects.
// In is server-to-local, Out is local-to-server.
type Traffic struct {
	In  atomic.Int64
	Out atomic.Int64
}

func (t *Traffic) Snapshot() (in, out int64) {
	if t == nil {
		return 0, 0
	}
	return t.In.Load(), t.Out.Load()
}

// Forwarder owns one local listener and sends accepted connections through the
// supplied dialer (normally an SSH tunnel client). It never falls back to a
// direct dial on its own.
type Forwarder struct {
	spec      domain.Forward
	listener  net.Listener
	dialer    chain.Dialer
	traffic   *Traffic
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	closeOnce sync.Once
	mu        sync.Mutex
	active    map[net.Conn]struct{}
	done      chan struct{}
	errMu     sync.Mutex
	err       error
}

func Start(ctx context.Context, spec domain.Forward, dialer chain.Dialer) (*Forwarder, error) {
	return StartWithTraffic(ctx, spec, dialer, nil)
}

func StartWithTraffic(ctx context.Context, spec domain.Forward, dialer chain.Dialer, traffic *Traffic) (*Forwarder, error) {
	if dialer == nil {
		return nil, domain.NewError(domain.ErrConfig, "forward dialer", fmt.Errorf("dialer is nil"))
	}
	if spec.RemoteHost == "" || spec.RemotePort <= 0 || spec.LocalPort < 0 {
		return nil, domain.NewError(domain.ErrConfig, "forward rule", fmt.Errorf("invalid local/remote address"))
	}
	lc := net.ListenConfig{}
	listener, err := lc.Listen(ctx, "tcp", spec.LocalAddress())
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			return nil, domain.NewError(domain.ErrPortInUse, "listen local port", err)
		}
		return nil, domain.NewError(domain.ErrForward, "listen local port", err)
	}

	fctx, cancel := context.WithCancel(ctx)
	f := &Forwarder{
		spec:     spec,
		listener: listener,
		dialer:   dialer,
		traffic:  traffic,
		cancel:   cancel,
		active:   make(map[net.Conn]struct{}),
		done:     make(chan struct{}),
	}
	f.wg.Add(1)
	go f.acceptLoop(fctx)
	return f, nil
}

func (f *Forwarder) Addr() net.Addr { return f.listener.Addr() }

// Done closes when the accept loop stops, either because the forwarder was
// closed or because of a permanent listener error.
func (f *Forwarder) Done() <-chan struct{} { return f.done }

func (f *Forwarder) Err() error {
	f.errMu.Lock()
	defer f.errMu.Unlock()
	return f.err
}

func (f *Forwarder) setErr(err error) {
	f.errMu.Lock()
	f.err = err
	f.errMu.Unlock()
}

func (f *Forwarder) acceptLoop(ctx context.Context) {
	defer f.wg.Done()
	defer close(f.done)
	for {
		conn, err := f.listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Temporary() {
				select {
				case <-ctx.Done():
					return
				case <-time.After(50 * time.Millisecond):
				}
				continue
			}
			f.setErr(err)
			return
		}
		f.wg.Add(1)
		go func(local net.Conn) {
			defer f.wg.Done()
			defer local.Close()
			f.mu.Lock()
			f.active[local] = struct{}{}
			f.mu.Unlock()
			defer func() {
				f.mu.Lock()
				delete(f.active, local)
				f.mu.Unlock()
			}()
			remote, err := f.dialer.DialContext(ctx, "tcp", f.spec.RemoteAddress())
			if err != nil {
				return
			}
			defer remote.Close()
			f.mu.Lock()
			f.active[remote] = struct{}{}
			f.mu.Unlock()
			defer func() {
				f.mu.Lock()
				delete(f.active, remote)
				f.mu.Unlock()
			}()

			done := make(chan struct{}, 2)
			go func() {
				n, _ := io.Copy(remote, local)
				if f.traffic != nil {
					f.traffic.Out.Add(n)
				}
				done <- struct{}{}
			}()
			go func() {
				n, _ := io.Copy(local, remote)
				if f.traffic != nil {
					f.traffic.In.Add(n)
				}
				done <- struct{}{}
			}()
			<-done
			// One direction ended (client closed, remote closed, or an
			// error); close both sides so the other copy cannot stay blocked
			// in a half-open state and block Tunnel.Stop.
			_ = local.Close()
			_ = remote.Close()
			<-done
		}(conn)
	}
}

func (f *Forwarder) Close() {
	if f == nil {
		return
	}
	f.closeOnce.Do(func() {
		f.cancel()
		_ = f.listener.Close()
		f.mu.Lock()
		for conn := range f.active {
			_ = conn.Close()
		}
		f.mu.Unlock()
		f.wg.Wait()
	})
}
