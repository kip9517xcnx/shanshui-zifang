package route

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand/v2"
	"net"
	"os"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
	"golang.org/x/crypto/ssh"
)

type SessionState string

const (
	StateIdle           SessionState = "idle"
	StateConnecting     SessionState = "connecting"
	StateReady          SessionState = "ready"
	StateRetrying       SessionState = "retrying"
	StateWaitingHostKey SessionState = "waiting-hostkey"
	StateDegraded       SessionState = "degraded"
	StateFailed         SessionState = "failed"
	StateStopped        SessionState = "stopped"
)

type HopState string

const (
	HopPending        HopState = "pending"
	HopConnecting     HopState = "connecting"
	HopReady          HopState = "ready"
	HopWaitingHostKey HopState = "waiting-hostkey"
	HopRetrying       HopState = "retrying"
	HopFailed         HopState = "failed"
	HopExitUnverified HopState = "exit-unverified"
	HopDegraded       HopState = "degraded"
)

const (
	initialRetryDelay = time.Second
	maxRetryDelay     = 60 * time.Second
	stableResetDelay  = 60 * time.Second
	initialProbeDelay = 5 * time.Second
	maxProbeDelay     = 60 * time.Second
)

type HopConfig struct {
	Kind    string
	ID      string
	Name    string
	Address string
	Server  Server
	Proxy   Proxy
}

func HopConfigs(expanded []ExpandedHop) []HopConfig {
	out := make([]HopConfig, 0, len(expanded))
	for _, hop := range expanded {
		out = append(out, HopConfig{
			Kind: hop.Kind, ID: hop.ID, Name: hop.Name, Address: hop.Address,
			Server: hop.Server, Proxy: hop.Proxy,
		})
	}
	return out
}

// HostKeyWaiter receives host-key confirmation outcomes. *Session implements
// it; sshauth.Waiter has the same method set, so a value of this interface can
// be passed to sshauth.Service.Callback.
type HostKeyWaiter interface {
	HostKeyConfirmed(address string)
	HostKeyRejected(address string, reason string)
}

type TorClient interface {
	chain.Dialer
	Done() <-chan struct{}
	Close()
}

// TorStarter opens a private Tor instance bound to this hop's upstream dialer.
type TorStarter func(context.Context, string, chain.Dialer, bool, func(int, string)) (TorClient, error)

type SessionConfig struct {
	StartTor  TorStarter
	Key       string
	RouteID   string
	Hops      []HopConfig
	KeepAlive time.Duration
	// HostKey builds the callback for one server. The session passes itself as
	// the waiter so sshauth can resume it after confirmation.
	HostKey func(waiter HostKeyWaiter, serverID, address string) ssh.HostKeyCallback
	// Probe overrides the final-proxy SOCKS5 handshake probe in tests.
	Probe    func(ctx context.Context, hop HopConfig, base chain.Dialer) error
	OnStatus func(Status)
	// ServerAllowed reports whether a server hop may connect. The manager uses
	// it to cut dependent routes and forwards while the server is stopped.
	ServerAllowed func(serverID string) bool
}

type HopStatus struct {
	Index           int    `json:"index"`
	Kind            string `json:"kind"`
	ID              string `json:"id"`
	Name            string `json:"name"`
	Address         string `json:"address,omitempty"`
	State           string `json:"state"`
	Error           string `json:"error,omitempty"`
	Fingerprint     string `json:"fingerprint,omitempty"`
	ConnectedAt     int64  `json:"connectedAt,omitempty"`
	ExitUnverified  bool   `json:"exitUnverified,omitempty"`
	Bootstrap       *int   `json:"bootstrap,omitempty"`
	BootstrapDetail string `json:"bootstrapDetail,omitempty"`
}

type Status struct {
	SessionKey string `json:"sessionKey"`
	RouteID    string `json:"routeId"`
	State      string `json:"state"`
	Error      string `json:"error,omitempty"`
	// RetryAt is when the next automatic attempt runs, in Unix milliseconds.
	// It is zero except while the session is retrying with a countdown.
	RetryAt int64 `json:"retryAt,omitempty"`
	// RetryCount is the current consecutive retry streak, reset on success.
	RetryCount   int         `json:"retryCount,omitempty"`
	HasConnected bool        `json:"hasConnected,omitempty"`
	Hops         []HopStatus `json:"hops"`
}

type ErrRouteNotReady struct {
	State string
}

func (e *ErrRouteNotReady) Error() string {
	if e.State != "" {
		return "route not ready: " + e.State
	}
	return "route not ready"
}

// ServerDisabledError reports a hop whose server was stopped from the server
// page. The session keeps retrying; the manager gate lets it connect again
// once the server is started.
type ServerDisabledError struct {
	Name string
}

func (e *ServerDisabledError) Error() string {
	return "服务器已停止：" + e.Name
}

type HopError struct {
	Index int
	Kind  string
	ID    string
	Name  string
	Err   error
}

func (e *HopError) Error() string {
	return fmt.Sprintf("hop %d %s %s: %v", e.Index+1, e.Kind, e.Name, e.Err)
}

func (e *HopError) Unwrap() error { return e.Err }

type Session struct {
	cfg    SessionConfig
	hops   []*hopRuntime
	dialer chain.Dialer

	mu             sync.Mutex
	state          SessionState
	generation     uint64 // Changes when an upstream hop is invalidated.
	lastErr        error
	retryAt        time.Time
	retryCount     int
	hasConnected   bool
	waitingAddress string
	probeRunning   bool
	probeMu        sync.Mutex

	ctx       context.Context
	cancel    context.CancelFunc
	startOnce sync.Once
	tasks     taskGroup

	reconnectCh       chan struct{}
	retryCh           chan struct{}
	wakeCh            chan struct{}
	hostKeyCh         chan struct{}
	hostKeyRejectedCh chan struct{}
}

func NewSession(cfg SessionConfig) (*Session, error) {
	if len(cfg.Hops) == 0 {
		return nil, domain.NewError(domain.ErrConfig, "route session", fmt.Errorf("route has no hops"))
	}
	if cfg.HostKey == nil {
		return nil, domain.NewError(domain.ErrConfig, "route session", fmt.Errorf("host key callback is required"))
	}
	s := &Session{
		cfg:               cfg,
		state:             StateIdle,
		reconnectCh:       make(chan struct{}, 1),
		retryCh:           make(chan struct{}, 1),
		wakeCh:            make(chan struct{}, 1),
		hostKeyCh:         make(chan struct{}, 1),
		hostKeyRejectedCh: make(chan struct{}, 1),
	}
	var base chain.Dialer = chain.Direct{}
	var proxyTimeout time.Duration
	for i, hop := range cfg.Hops {
		if !(RouteHop{Kind: hop.Kind, ID: hop.ID}).validKind() {
			return nil, domain.NewError(domain.ErrConfig, "route session", fmt.Errorf("hop %d has invalid kind %q", i, hop.Kind))
		}
		if hop.Kind != HopTor && hop.Address == "" {
			return nil, domain.NewError(domain.ErrConfig, "route session", fmt.Errorf("hop %d has empty address", i))
		}
		if i > 0 && base == nil {
			return nil, domain.NewError(domain.ErrConfig, "route session", fmt.Errorf("hop %d has no base dialer", i))
		}
		if hop.Kind == HopTor {
			proxyTimeout = chain.TorSOCKSHandshakeTimeout
		}
		h := newHopRuntime(hop, i, base, proxyTimeout)
		h.waiter = s
		s.hops = append(s.hops, h)
		base = h
	}
	s.dialer = base
	return s, nil
}

func (s *Session) Key() string     { return s.cfg.Key }
func (s *Session) RouteID() string { return s.cfg.RouteID }

// TorClient returns the live client for one Tor hop, if it is ready.
func (s *Session) TorClient(index int) TorClient {
	if index < 0 || index >= len(s.hops) {
		return nil
	}
	hop := s.hops[index]
	hop.mu.RLock()
	defer hop.mu.RUnlock()
	if hop.cfg.Kind != HopTor || hop.state != HopReady {
		return nil
	}
	return hop.tor
}

func (s *Session) Start(ctx context.Context) {
	if ctx == nil {
		ctx = context.Background()
	}
	s.startOnce.Do(func() {
		runCtx, cancel := context.WithCancel(ctx)
		s.mu.Lock()
		s.ctx = runCtx
		s.cancel = cancel
		s.mu.Unlock()
		if !s.tasks.Add() {
			return
		}
		go s.run(runCtx)
	})
}

func (s *Session) Stop() {
	// Claim an unstarted session so a concurrent Start cannot revive it after
	// its manager has released the last owner. Otherwise run owns cleanup.
	s.startOnce.Do(s.finishStop)
	s.mu.Lock()
	cancel := s.cancel
	s.cancel = nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.tasks.CloseAndWait()
}

func (s *Session) finishStop() {
	s.mu.Lock()
	s.setStateLocked(StateStopped, nil)
	s.retryCount = 0
	s.waitingAddress = ""
	s.mu.Unlock()
	for i := len(s.hops) - 1; i >= 0; i-- {
		s.hops[i].closeClient()
		s.hops[i].setState(HopPending, nil)
	}
	s.emitStatus()
}

// Retry wakes a failed or waiting session so it reconnects.
func (s *Session) Retry() {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch s.state {
	case StateRetrying:
		s.wake()
	case StateFailed, StateWaitingHostKey, StateDegraded:
		select {
		case s.retryCh <- struct{}{}:
		default:
		}
	}
}

func (s *Session) HostKeyConfirmed(address string) {
	s.mu.Lock()
	waiting := s.waitingAddress
	s.mu.Unlock()
	if waiting != "" && address != "" && waiting != address {
		return
	}
	select {
	case s.hostKeyCh <- struct{}{}:
	default:
	}
}

func (s *Session) HostKeyRejected(address, reason string) {
	s.mu.Lock()
	waiting := s.waitingAddress
	s.mu.Unlock()
	if waiting != "" && address != "" && waiting != address {
		return
	}
	select {
	case s.hostKeyRejectedCh <- struct{}{}:
	default:
	}
}

func (s *Session) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

// OpenSSHSession opens an interactive channel on the route's final SSH hop.
func (s *Session) OpenSSHSession() (*ssh.Session, error) {
	s.mu.Lock()
	state := s.state
	s.mu.Unlock()
	if state != StateReady {
		return nil, &ErrRouteNotReady{State: string(state)}
	}
	last := s.hops[len(s.hops)-1]
	if last.cfg.Kind != HopServer {
		return nil, fmt.Errorf("terminal requires an SSH server as the final hop")
	}
	last.mu.RLock()
	client := last.client
	last.mu.RUnlock()
	if client == nil {
		return nil, &ErrRouteNotReady{State: string(StateStopped)}
	}
	return client.NewSession()
}

func (s *Session) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	s.mu.Lock()
	state, gen := s.state, s.generation
	s.mu.Unlock()
	if state != StateReady && state != StateDegraded {
		return nil, &ErrRouteNotReady{State: string(state)}
	}
	conn, err := s.dialer.DialContext(ctx, network, address)
	if err != nil {
		// Closing a tab cancels its in-flight dial without changing route health.
		if ctx.Err() == context.Canceled {
			return nil, context.Canceled
		}
		if s.lastHopIsProxy() && !isTargetReply(err, len(s.hops)-1) {
			s.finishExit(gen, false, err)
		}
		return nil, err
	}
	if s.lastHopIsProxy() {
		s.finishExit(gen, true, nil)
	}
	return conn, nil
}

func (s *Session) run(ctx context.Context) {
	defer s.tasks.Done()
	defer s.finishStop()
	delay := initialRetryDelay
	for {
		if ctx.Err() != nil {
			return
		}
		gen := s.setState(StateConnecting, nil)
		err := s.connectAll(ctx, gen)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			connectedAt := time.Now()
			select {
			case <-ctx.Done():
				return
			case <-s.reconnectCh:
				// Only a connection that stayed up for stableResetDelay may
				// reset the backoff; a flapping link keeps backing off.
				if time.Since(connectedAt) >= stableResetDelay {
					delay = initialRetryDelay
				}
				s.setRetrying(s.lastError(), delay)
				if !s.sleep(ctx, delay) {
					return
				}
				delay = nextDelay(delay)
			case <-s.retryCh:
			}
			continue
		}

		var pending *sshclient.HostKeyPendingError
		if errors.As(err, &pending) {
			s.mu.Lock()
			s.waitingAddress = pending.Address
			s.mu.Unlock()
			s.setState(StateWaitingHostKey, err)
			select {
			case <-ctx.Done():
				return
			case <-s.hostKeyCh:
				s.clearWaitingAddress()
				delay = initialRetryDelay
			case <-s.hostKeyRejectedCh:
				s.clearWaitingAddress()
				s.setState(StateFailed, err)
				if !waitForRetry(ctx, s.retryCh) {
					return
				}
				delay = initialRetryDelay
			case <-s.retryCh:
				s.clearWaitingAddress()
				delay = initialRetryDelay
			}
			continue
		}

		if errors.Is(err, sshclient.ErrHostKeyRejected) ||
			errors.Is(err, sshclient.ErrHostKeyMismatch) ||
			domain.Fatal(err) {
			s.setState(StateFailed, err)
			if !waitForRetry(ctx, s.retryCh) {
				return
			}
			delay = initialRetryDelay
			continue
		}

		s.setRetrying(err, delay)
		log.Printf("route session %s: retry after %v", s.cfg.Key, err)
		if !s.sleep(ctx, delay) {
			return
		}
		delay = nextDelay(delay)
	}
}

func (s *Session) connectAll(ctx context.Context, gen uint64) error {
	for i, hop := range s.hops {
		if hop.cfg.Kind == HopProxy {
			// The last proxy gets its state from probeLastProxy.
			if i != len(s.hops)-1 {
				hop.setState(HopReady, nil)
			}
			continue
		}
		if hop.ready() {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if hop.cfg.Kind == HopServer && s.cfg.ServerAllowed != nil && !s.cfg.ServerAllowed(hop.cfg.Server.ID) {
			err := &ServerDisabledError{Name: hop.cfg.Name}
			hop.closeClient()
			hop.setState(HopRetrying, err)
			s.emitStatus()
			return err
		}
		hop.setState(HopConnecting, nil)
		s.emitStatus()
		err := hop.ensure(ctx, s.cfg, s.emitStatus)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			hop.setState(hopStateForError(err), err)
			s.emitStatus()
			return err
		}
		hop.setState(HopReady, nil)
		s.watchHop(i, hop)
		s.emitStatus()
	}

	if err := s.disabledHopError(); err != nil {
		s.emitStatus()
		return err
	}
	if s.lastHopIsProxy() {
		return s.probeLastProxy(ctx, gen)
	}
	s.mu.Lock()
	if s.generation != gen {
		s.mu.Unlock()
		return &ErrRouteNotReady{State: string(StateRetrying)}
	}
	s.setStateLocked(StateReady, nil)
	s.mu.Unlock()
	s.emitStatus()
	return nil
}

func (s *Session) watchHop(index int, hop *hopRuntime) {
	hop.mu.RLock()
	client, tor := hop.client, hop.tor
	gen := hop.clientGen
	hop.mu.RUnlock()
	if client == nil && tor == nil {
		return
	}
	if !s.tasks.Add() {
		return
	}
	go func() {
		defer s.tasks.Done()
		if tor != nil {
			select {
			case <-tor.Done():
			case <-s.ctx.Done():
				return
			}
		} else {
			_ = client.Wait()
		}
		hop.mu.RLock()
		current := hop.clientGen
		hop.mu.RUnlock()
		if current != gen {
			return
		}
		s.onHopDown(index)
	}()
}

func (s *Session) onHopDown(index int) {
	err := fmt.Errorf("hop %d %s disconnected", index+1, s.hops[index].cfg.Name)
	log.Printf("route session %s: %v", s.cfg.Key, err)
	s.invalidateHop(index, err)
}

// invalidateHop drops the given hop and everything after it, then asks the run
// loop to reconnect. The manager's server gate decides whether it may.
func (s *Session) invalidateHop(index int, err error) {
	s.mu.Lock()
	if s.state == StateStopped || s.state == StateFailed {
		s.mu.Unlock()
		return
	}
	trigger := s.state == StateReady || s.state == StateDegraded
	s.generation++
	s.lastErr = err
	if trigger || s.state == StateConnecting {
		s.state = StateRetrying
	}
	s.mu.Unlock()

	for j := len(s.hops) - 1; j >= index; j-- {
		if s.hops[j].cfg.Kind != HopProxy {
			s.hops[j].closeClient()
			s.hops[j].setState(HopRetrying, err)
		}
	}
	s.emitStatus()
	if trigger {
		select {
		case s.reconnectCh <- struct{}{}:
		default:
		}
	}
}

// invalidateServer drops every dependent connection when a server is stopped.
func (s *Session) invalidateServer(serverID string) {
	for i, hop := range s.hops {
		if hop.cfg.Kind == HopServer && hop.cfg.Server.ID == serverID {
			s.invalidateHop(i, &ServerDisabledError{Name: hop.cfg.Name})
			return
		}
	}
}

// usesServer reports whether this session's path contains the server.
func (s *Session) usesServer(serverID string) bool {
	for _, hop := range s.hops {
		if hop.cfg.Kind == HopServer && hop.cfg.Server.ID == serverID {
			return true
		}
	}
	return false
}

// wake interrupts only the current backoff. The caller holds s.mu.
func (s *Session) wake() {
	select {
	case s.wakeCh <- struct{}{}:
	default:
	}
}

func (s *Session) wakeForServer(serverID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state == StateRetrying && s.usesServer(serverID) {
		s.wake()
	}
}

// sleep waits for the delay, a manual retry, or a server becoming available.
func (s *Session) sleep(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-s.wakeCh:
		return true
	case <-timer.C:
		return true
	}
}

// disabledHopError is the final gate check before a session reports ready, so
// a server stopped during connectAll cannot slip through.
func (s *Session) disabledHopError() error {
	if s.cfg.ServerAllowed == nil {
		return nil
	}
	for _, hop := range s.hops {
		if hop.cfg.Kind != HopServer || s.cfg.ServerAllowed(hop.cfg.Server.ID) {
			continue
		}
		err := &ServerDisabledError{Name: hop.cfg.Name}
		hop.closeClient()
		hop.setState(HopRetrying, err)
		return err
	}
	return nil
}

func (s *Session) probeLastProxy(ctx context.Context, gen uint64) error {
	s.probeMu.Lock()
	defer s.probeMu.Unlock()
	last := s.hops[len(s.hops)-1]
	s.mu.Lock()
	if s.generation != gen || (s.state != StateConnecting && s.state != StateDegraded) {
		s.mu.Unlock()
		return &ErrRouteNotReady{State: string(StateRetrying)}
	}
	last.setState(HopConnecting, nil)
	s.mu.Unlock()
	s.emitStatus()
	var err error
	if s.cfg.Probe != nil {
		err = s.cfg.Probe(ctx, last.cfg, last.base)
	} else {
		err = last.socks.Probe(ctx)
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !s.finishExit(gen, false, err) {
		return &ErrRouteNotReady{State: string(StateRetrying)}
	}
	if isAuthConfigError(err) {
		return err
	}
	return nil
}

// A probe and a dial observe the same exit, but only a successful dial verifies
// a destination. Neither may publish health for a replaced upstream.
func (s *Session) finishExit(gen uint64, verified bool, err error) bool {
	s.mu.Lock()
	if s.generation != gen || (s.state != StateConnecting && s.state != StateReady && s.state != StateDegraded) {
		s.mu.Unlock()
		return false
	}
	last := s.hops[len(s.hops)-1]
	last.mu.Lock()
	state, hopState := StateReady, HopReady
	switch {
	case isAuthConfigError(err):
		state, hopState = StateFailed, HopFailed
	case err != nil:
		state, hopState = StateDegraded, HopDegraded
	case verified:
		last.exitVerified = true
	case !last.exitVerified:
		hopState = HopExitUnverified
	}
	changed := err != nil || s.state != state || last.state != hopState
	last.state, last.lastErr = hopState, err
	last.mu.Unlock()
	s.setStateLocked(state, err)
	s.mu.Unlock()
	if changed {
		s.emitStatus()
	}
	if state == StateDegraded {
		s.startProbeLoop()
	}
	return true
}

func (s *Session) startProbeLoop() {
	s.mu.Lock()
	if s.probeRunning || s.ctx == nil || s.cancel == nil {
		s.mu.Unlock()
		return
	}
	s.probeRunning = true
	ctx := s.ctx
	s.mu.Unlock()

	if !s.tasks.Add() {
		s.mu.Lock()
		s.probeRunning = false
		s.mu.Unlock()
		return
	}
	go func() {
		defer s.tasks.Done()
		defer func() {
			s.mu.Lock()
			s.probeRunning = false
			s.mu.Unlock()
		}()
		delay := initialProbeDelay
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			s.mu.Lock()
			state, gen := s.state, s.generation
			s.mu.Unlock()
			if state != StateDegraded {
				return
			}
			s.probeLastProxy(ctx, gen)
			s.mu.Lock()
			state = s.state
			s.mu.Unlock()
			if state != StateDegraded {
				return
			}
			delay = nextDelayCap(delay, maxProbeDelay)
		}
	}()
}

func (s *Session) lastHopIsProxy() bool {
	return len(s.hops) > 0 && s.hops[len(s.hops)-1].cfg.Kind == HopProxy
}

func (s *Session) lastError() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastErr
}

func (s *Session) clearWaitingAddress() {
	s.mu.Lock()
	s.waitingAddress = ""
	s.mu.Unlock()
}

func (s *Session) setState(state SessionState, err error) uint64 {
	s.mu.Lock()
	gen := s.generation
	s.setStateLocked(state, err)
	s.mu.Unlock()
	s.emitStatus()
	return gen
}

func (s *Session) setStateLocked(state SessionState, err error) {
	s.state = state
	if state == StateConnecting {
		// A second click may have arrived after the first signal was consumed
		// or raced the timer. Neither signal belongs to the next attempt.
		select {
		case <-s.wakeCh:
		default:
		}
		select {
		case <-s.retryCh:
		default:
		}
	}
	if state != StateRetrying {
		s.retryAt = time.Time{}
	}
	if state == StateReady {
		s.hasConnected = true
		s.retryCount = 0
	}
	s.lastErr = err
}

// setRetrying enters the retrying state and records when the next automatic
// attempt runs, so the UI can show a real countdown instead of a guess.
func (s *Session) setRetrying(err error, delay time.Duration) {
	s.mu.Lock()
	s.state = StateRetrying
	if err != nil {
		s.lastErr = err
	}
	s.retryAt = time.Now().Add(delay)
	s.retryCount++
	status := s.statusLocked()
	cb := s.cfg.OnStatus
	s.mu.Unlock()
	if cb != nil {
		cb(status)
	}
}

func (s *Session) emitStatus() {
	status := s.Status()
	if cb := s.cfg.OnStatus; cb != nil {
		cb(status)
	}
}

func (s *Session) statusLocked() Status {
	status := Status{
		SessionKey:   s.cfg.Key,
		RouteID:      s.cfg.RouteID,
		State:        string(s.state),
		HasConnected: s.hasConnected,
	}
	if s.lastErr != nil {
		status.Error = s.lastErr.Error()
	}
	if !s.retryAt.IsZero() {
		status.RetryAt = s.retryAt.UnixMilli()
	}
	if s.retryCount > 0 {
		status.RetryCount = s.retryCount
	}
	for _, hop := range s.hops {
		status.Hops = append(status.Hops, hop.status())
	}
	return status
}

type hopRuntime struct {
	cfg    HopConfig
	index  int
	base   chain.Dialer
	waiter HostKeyWaiter
	socks  *chain.SOCKS5

	mu              sync.RWMutex
	client          *ssh.Client
	tor             TorClient
	torCancel       context.CancelFunc
	bootstrap       int
	bootstrapDetail string
	clientGen       uint64
	connectedAt     time.Time
	state           HopState
	lastErr         error
	fingerprint     string
	exitVerified    bool
}

func newHopRuntime(cfg HopConfig, index int, base chain.Dialer, proxyTimeout time.Duration) *hopRuntime {
	h := &hopRuntime{cfg: cfg, index: index, base: base, state: HopPending, bootstrap: -1}
	if cfg.Kind == HopProxy {
		h.socks = &chain.SOCKS5{
			Base: base, ProxyAddr: cfg.Address, HandshakeTimeout: proxyTimeout,
			Username: cfg.Proxy.Username, Password: cfg.Proxy.Password,
		}
	}
	return h
}

func (h *hopRuntime) ensure(ctx context.Context, cfg SessionConfig, emit func()) error {
	if h.cfg.Kind == HopTor {
		return h.ensureTor(ctx, cfg, emit)
	}
	if h.cfg.Kind == HopProxy {
		h.setState(HopReady, nil)
		return nil
	}
	auth, err := serverAuth(h.cfg.Server)
	if err != nil {
		return err
	}
	hostKey := cfg.HostKey(h.waiter, h.cfg.Server.ID, h.cfg.Address)
	if hostKey == nil {
		return domain.NewError(domain.ErrConfig, "host key callback", fmt.Errorf("nil callback for %s", h.cfg.Server.ID))
	}
	wrapped := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		h.mu.Lock()
		h.fingerprint = ssh.FingerprintSHA256(key)
		h.mu.Unlock()
		return hostKey(hostname, remote, key)
	}
	client, err := sshclient.Connect(ctx, sshclient.Config{
		Target: domain.SSHTarget{
			Host: h.cfg.Server.Host, Port: h.cfg.Server.Port, User: h.cfg.Server.User,
		},
		Auth:            auth,
		HostKeyCallback: wrapped,
		Dialer:          h.base,
		KeepAlive:       cfg.KeepAlive,
	})
	if err != nil {
		return err
	}
	h.mu.Lock()
	old := h.client
	h.client = client
	h.clientGen++
	h.connectedAt = time.Now()
	h.state = HopReady
	h.lastErr = nil
	h.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (h *hopRuntime) ensureTor(ctx context.Context, cfg SessionConfig, emit func()) error {
	if cfg.StartTor == nil {
		return domain.NewError(domain.ErrConfig, "Tor", fmt.Errorf("请先准备 Tor 网络组件"))
	}
	boot, cancel := context.WithCancel(ctx)
	defer cancel()
	h.mu.Lock()
	gen := h.clientGen
	h.torCancel = cancel
	h.mu.Unlock()
	// A session owns its Tor process and guard state independently.
	client, err := cfg.StartTor(boot, fmt.Sprintf("%s/%s/%d", cfg.Key, cfg.RouteID, h.index), h.base, false, func(p int, detail string) {
		h.mu.Lock()
		if h.clientGen != gen {
			h.mu.Unlock()
			return
		}
		h.bootstrap, h.bootstrapDetail = p, detail
		h.mu.Unlock()
		emit()
	})
	h.mu.Lock()
	if h.clientGen != gen {
		h.mu.Unlock()
		if client != nil {
			client.Close()
		}
		return &ErrRouteNotReady{State: string(HopRetrying)}
	}
	h.torCancel = nil
	// A failed attempt also retires its progress callback.
	h.clientGen++
	if err != nil {
		h.mu.Unlock()
		return err
	}
	h.tor = client
	h.connectedAt = time.Now()
	h.mu.Unlock()
	return nil
}

func (h *hopRuntime) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if h.cfg.Kind == HopProxy {
		conn, err := h.socks.DialContext(ctx, network, address)
		if err != nil {
			var upstream *HopError
			if errors.As(err, &upstream) {
				return nil, err
			}
			return nil, &HopError{Index: h.index, Kind: h.cfg.Kind, ID: h.cfg.ID, Name: h.cfg.Name, Err: err}
		}
		return conn, nil
	}

	h.mu.RLock()
	client, tor := h.client, h.tor
	gen := h.clientGen
	state := h.state
	h.mu.RUnlock()
	if (client == nil && tor == nil) || state != HopReady {
		return nil, &ErrRouteNotReady{State: string(state)}
	}
	var conn net.Conn
	var err error
	if tor != nil {
		conn, err = tor.DialContext(ctx, network, address)
	} else {
		conn, err = dialWithContext(ctx, func() (net.Conn, error) { return client.Dial(network, address) })
	}
	if err != nil {
		return nil, &HopError{Index: h.index, Kind: h.cfg.Kind, ID: h.cfg.ID, Name: h.cfg.Name, Err: err}
	}
	h.mu.RLock()
	changed := h.clientGen != gen
	h.mu.RUnlock()
	if changed {
		_ = conn.Close()
		return nil, &ErrRouteNotReady{State: string(HopRetrying)}
	}
	return conn, nil
}

func (h *hopRuntime) ready() bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.cfg.Kind == HopProxy {
		return h.state == HopReady || h.state == HopExitUnverified
	}
	return h.state == HopReady && (h.client != nil || h.tor != nil)
}

func (h *hopRuntime) setState(state HopState, err error) {
	h.mu.Lock()
	h.state = state
	h.lastErr = err
	if state == HopConnecting {
		h.bootstrap, h.bootstrapDetail = -1, ""
	}
	h.mu.Unlock()
}

func (h *hopRuntime) status() HopStatus {
	h.mu.RLock()
	defer h.mu.RUnlock()
	status := HopStatus{
		Index: h.index, Kind: h.cfg.Kind, ID: h.cfg.ID, Name: h.cfg.Name,
		Address: h.cfg.Address, State: string(h.state), Fingerprint: h.fingerprint,
		ExitUnverified: h.state == HopExitUnverified,
	}
	if h.cfg.Kind == HopTor && h.bootstrap >= 0 {
		p := h.bootstrap
		status.Bootstrap = &p
		status.BootstrapDetail = h.bootstrapDetail
	}
	if !h.connectedAt.IsZero() {
		status.ConnectedAt = h.connectedAt.UnixMilli()
	}
	if h.lastErr != nil {
		status.Error = h.lastErr.Error()
	}
	return status
}

func (h *hopRuntime) closeClient() {
	h.mu.Lock()
	client, tor, cancel := h.client, h.tor, h.torCancel
	h.tor, h.torCancel, h.bootstrap = nil, nil, -1
	h.client = nil
	h.clientGen++
	h.connectedAt = time.Time{}
	h.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if tor != nil {
		tor.Close()
	}
	if client != nil {
		_ = client.Close()
	}
}

func hopStateForError(err error) HopState {
	if err == nil {
		return HopReady
	}
	if errors.Is(err, sshclient.ErrHostKeyPending) {
		return HopWaitingHostKey
	}
	if errors.Is(err, sshclient.ErrHostKeyRejected) || errors.Is(err, sshclient.ErrHostKeyMismatch) || domain.Fatal(err) {
		return HopFailed
	}
	return HopRetrying
}

func serverAuth(server Server) (domain.Auth, error) {
	switch server.AuthType {
	case AuthPassword:
		if server.Password == "" {
			return domain.Auth{}, domain.NewError(domain.ErrConfig, "server auth", fmt.Errorf("password is empty"))
		}
		return domain.Auth{Password: server.Password}, nil
	case AuthKey:
		if server.KeyPath == "" {
			return domain.Auth{}, domain.NewError(domain.ErrConfig, "server auth", fmt.Errorf("key path is empty"))
		}
		data, err := os.ReadFile(server.KeyPath)
		if err != nil {
			return domain.Auth{}, domain.NewError(domain.ErrConfig, "read private key", err)
		}
		return domain.Auth{PrivateKey: data, Passphrase: []byte(server.KeyPassphrase)}, nil
	default:
		return domain.Auth{}, domain.NewError(domain.ErrConfig, "server auth", fmt.Errorf("unsupported auth type %q", server.AuthType))
	}
}

func isAuthConfigError(err error) bool {
	return domain.IsKind(err, domain.ErrAuth) || domain.IsKind(err, domain.ErrConfig)
}

// A CONNECT reply from an earlier hop concerns the route to the next hop.
// Only the exit hop's reply concerns the caller's destination.
func isTargetReply(err error, exitIndex int) bool {
	var hop *HopError
	var reply *chain.SOCKS5ReplyError
	return errors.As(err, &hop) && hop.Index == exitIndex && errors.As(hop.Err, &reply)
}

func dialWithContext(ctx context.Context, dial func() (net.Conn, error)) (net.Conn, error) {
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, err := dial()
		ch <- result{conn: conn, err: err}
	}()
	select {
	case <-ctx.Done():
		go func() {
			result := <-ch
			if result.conn != nil {
				_ = result.conn.Close()
			}
		}()
		return nil, ctx.Err()
	case result := <-ch:
		return result.conn, result.err
	}
}

func sleepCtx(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

func waitForRetry(ctx context.Context, retry <-chan struct{}) bool {
	select {
	case <-ctx.Done():
		return false
	case <-retry:
		return true
	}
}

func nextDelay(current time.Duration) time.Duration {
	next := nextDelayCap(current, maxRetryDelay)
	// FR-A8: ±20% jitter, still capped at maxRetryDelay.
	jittered := time.Duration(float64(next) * (0.8 + rand.Float64()*0.4))
	if jittered > maxRetryDelay {
		jittered = maxRetryDelay
	}
	return jittered
}

func nextDelayCap(current, max time.Duration) time.Duration {
	next := current * 2
	if next > max {
		return max
	}
	return next
}

// taskGroup prevents Add-after-Wait races between Stop and goroutines started
// by the run loop (watchers, probe loop).
type taskGroup struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	closed bool
}

func (g *taskGroup) Add() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return false
	}
	g.wg.Add(1)
	return true
}

func (g *taskGroup) Done() { g.wg.Done() }

func (g *taskGroup) CloseAndWait() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
	g.wg.Wait()
}
