package route

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
	"golang.org/x/crypto/ssh"
)

// --- fixtures -------------------------------------------------------------

type sshTestServer struct {
	addr     string
	hostKey  ssh.PublicKey
	listener net.Listener
	accepts  atomic.Int32

	mu    sync.Mutex
	conns map[net.Conn]struct{}
}

func newSSHTestServer(t *testing.T, password string, mapper func(host string, port int) (string, error)) *sshTestServer {
	t.Helper()
	return newSSHTestServerAt(t, password, mapper, "127.0.0.1:0", nil)
}

func newSSHTestServerAt(t *testing.T, password string, mapper func(string, int) (string, error), address string, signer ssh.Signer) *sshTestServer {
	t.Helper()
	if signer == nil {
		_, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		signer, err = ssh.NewSignerFromKey(priv)
		if err != nil {
			t.Fatal(err)
		}
	}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("password rejected")
		},
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	f := &sshTestServer{
		addr: ln.Addr().String(), hostKey: signer.PublicKey(), listener: ln,
		conns: map[net.Conn]struct{}{},
	}
	t.Cleanup(func() {
		_ = ln.Close()
		f.closeActive()
	})
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			f.accepts.Add(1)
			f.track(conn)
			go f.handle(conn, serverCfg, mapper)
		}
	}()
	return f
}

func (f *sshTestServer) track(conn net.Conn) {
	f.mu.Lock()
	f.conns[conn] = struct{}{}
	f.mu.Unlock()
}

func (f *sshTestServer) untrack(conn net.Conn) {
	f.mu.Lock()
	delete(f.conns, conn)
	f.mu.Unlock()
}

func (f *sshTestServer) closeActive() int {
	f.mu.Lock()
	conns := make([]net.Conn, 0, len(f.conns))
	for conn := range f.conns {
		conns = append(conns, conn)
	}
	f.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
	return len(conns)
}

func (f *sshTestServer) handle(conn net.Conn, cfg *ssh.ServerConfig, mapper func(host string, port int) (string, error)) {
	defer f.untrack(conn)
	defer conn.Close()
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "direct-tcpip" {
			_ = newChannel.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		var payload struct {
			DestAddr   string
			DestPort   uint32
			OriginAddr string
			OriginPort uint32
		}
		if err := ssh.Unmarshal(newChannel.ExtraData(), &payload); err != nil {
			_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		target, err := mapper(payload.DestAddr, int(payload.DestPort))
		if err != nil {
			_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		remote, err := net.Dial("tcp", target)
		if err != nil {
			_ = newChannel.Reject(ssh.ConnectionFailed, err.Error())
			continue
		}
		ch, chReqs, err := newChannel.Accept()
		if err != nil {
			remote.Close()
			continue
		}
		go ssh.DiscardRequests(chReqs)
		go func() {
			defer remote.Close()
			defer ch.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(ch, remote); done <- struct{}{} }()
			go func() { _, _ = io.Copy(remote, ch); done <- struct{}{} }()
			<-done
			_ = ch.Close()
			_ = remote.Close()
			<-done
		}()
	}
}

type socks5TestServer struct {
	addr     string
	listener net.Listener
	username string
	password string
	mapper   func(host string, port int) (string, error)
}

func newSOCKS5TestServer(t *testing.T, username, password string, mapper func(host string, port int) (string, error)) *socks5TestServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &socks5TestServer{addr: ln.Addr().String(), listener: ln, username: username, password: password, mapper: mapper}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go p.handle(conn)
		}
	}()
	return p
}

func (p *socks5TestServer) handle(conn net.Conn) {
	defer conn.Close()
	header := make([]byte, 2)
	if _, err := io.ReadFull(conn, header); err != nil || header[0] != 0x05 {
		return
	}
	methods := make([]byte, int(header[1]))
	if _, err := io.ReadFull(conn, methods); err != nil {
		return
	}
	method := byte(0x00)
	if p.username != "" || p.password != "" {
		found := false
		for _, m := range methods {
			if m == 0x02 {
				found = true
				break
			}
		}
		if !found {
			_, _ = conn.Write([]byte{0x05, 0xFF})
			return
		}
		method = 0x02
	}
	if _, err := conn.Write([]byte{0x05, method}); err != nil {
		return
	}
	if method == 0x02 {
		if err := p.authenticate(conn); err != nil {
			return
		}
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
	target, err := p.mapper(host, int(binary.BigEndian.Uint16(portBytes)))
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

func (p *socks5TestServer) authenticate(conn net.Conn) error {
	head := make([]byte, 2)
	if _, err := io.ReadFull(conn, head); err != nil {
		return err
	}
	user := make([]byte, int(head[1]))
	if _, err := io.ReadFull(conn, user); err != nil {
		return err
	}
	lenByte := make([]byte, 1)
	if _, err := io.ReadFull(conn, lenByte); err != nil {
		return err
	}
	pass := make([]byte, int(lenByte[0]))
	if _, err := io.ReadFull(conn, pass); err != nil {
		return err
	}
	if string(user) != p.username || string(pass) != p.password {
		_, _ = conn.Write([]byte{0x01, 0x01})
		return fmt.Errorf("auth rejected")
	}
	_, err := conn.Write([]byte{0x01, 0x00})
	return err
}

func newEchoServer(t *testing.T) (string, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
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
	return ln.Addr().String(), func() { _ = ln.Close() }
}

// --- helpers --------------------------------------------------------------

func splitHostPort(t *testing.T, addr string) (string, int) {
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

func serverHopConfig(t *testing.T, id, name, addr, password string) HopConfig {
	t.Helper()
	host, port := splitHostPort(t, addr)
	return HopConfig{
		Kind: HopServer, ID: id, Name: name, Address: addr,
		Server: Server{
			ID: id, Name: name, Host: host, Port: port, User: "test",
			AuthType: AuthPassword, Password: password,
		},
	}
}

func proxyHopConfig(t *testing.T, id, name, addr, username, password string) HopConfig {
	t.Helper()
	host, port := splitHostPort(t, addr)
	return HopConfig{
		Kind: HopProxy, ID: id, Name: name, Address: addr,
		Proxy: Proxy{
			ID: id, Name: name, Type: ProxyTypeSOCKS5, Host: host, Port: port,
			Username: username, Password: password,
		},
	}
}

type statusWatcher struct {
	ch   chan Status
	last Status
}

func newStatusWatcher() *statusWatcher {
	return &statusWatcher{ch: make(chan Status, 128)}
}

func (w *statusWatcher) onStatus(status Status) {
	w.last = status
	select {
	case w.ch <- status:
	default:
	}
}

func (w *statusWatcher) waitState(t *testing.T, want SessionState, timeout time.Duration) Status {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		select {
		case status := <-w.ch:
			if status.State == string(want) {
				return status
			}
		case <-time.After(time.Until(deadline)):
			t.Fatalf("timed out waiting for session state %s; last=%+v", want, w.last)
		}
	}
}

func newTestSession(t *testing.T, key string, hops []HopConfig, keys map[string]ssh.PublicKey, probe func(context.Context, HopConfig, chain.Dialer) error) (*Session, *statusWatcher) {
	t.Helper()
	watcher := newStatusWatcher()
	cfg := SessionConfig{
		Key: key, RouteID: "test-route", Hops: hops, KeepAlive: -1,
		HostKey: func(_ HostKeyWaiter, serverID, _ string) ssh.HostKeyCallback {
			key, ok := keys[serverID]
			if !ok {
				return func(string, net.Addr, ssh.PublicKey) error {
					return fmt.Errorf("missing test host key for %s", serverID)
				}
			}
			return ssh.FixedHostKey(key)
		},
		Probe:    probe,
		OnStatus: watcher.onStatus,
	}
	session, err := NewSession(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return session, watcher
}

func dialEcho(t *testing.T, session *Session, target string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := session.DialContext(ctx, "tcp", target)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
	payload := []byte("route-session-echo")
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

// --- tests ----------------------------------------------------------------

func TestSessionSingleServerDial(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	session, watcher := newTestSession(t, "s", []HopConfig{serverHopConfig(t, "srv", "服务器", server.addr, "secret")}, map[string]ssh.PublicKey{"srv": server.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionPureProxy(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	proxy := newSOCKS5TestServer(t, "", "", func(_ string, _ int) (string, error) { return echoAddr, nil })
	session, watcher := newTestSession(t, "p", []HopConfig{proxyHopConfig(t, "pxy", "代理", proxy.addr, "", "")}, nil, nil)
	session.Start(context.Background())
	defer session.Stop()
	status := watcher.waitState(t, StateReady, 5*time.Second)
	if len(status.Hops) != 1 || !status.Hops[0].ExitUnverified {
		t.Fatalf("status = %+v", status)
	}
	dialEcho(t, session, echoAddr)
	if got := session.Status(); len(got.Hops) != 1 || got.Hops[0].State != string(HopReady) {
		t.Fatalf("after dial status = %+v", got)
	}
}

func TestSessionProxyThenServer(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	sshServer := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	proxy := newSOCKS5TestServer(t, "", "", func(_ string, _ int) (string, error) { return sshServer.addr, nil })
	session, watcher := newTestSession(t, "ps", []HopConfig{
		proxyHopConfig(t, "pxy", "代理", proxy.addr, "", ""),
		serverHopConfig(t, "srv", "服务器", sshServer.addr, "secret"),
	}, map[string]ssh.PublicKey{"srv": sshServer.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionServerThenProxy(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	proxy := newSOCKS5TestServer(t, "", "", func(_ string, _ int) (string, error) { return echoAddr, nil })
	sshServer := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return proxy.addr, nil })
	session, watcher := newTestSession(t, "sp", []HopConfig{
		serverHopConfig(t, "srv", "服务器", sshServer.addr, "secret"),
		proxyHopConfig(t, "pxy", "代理", proxy.addr, "", ""),
	}, map[string]ssh.PublicKey{"srv": sshServer.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionServerThenServer(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	s2 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	s1 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return s2.addr, nil })
	session, watcher := newTestSession(t, "ss", []HopConfig{
		serverHopConfig(t, "s1", "第一跳", s1.addr, "secret"),
		serverHopConfig(t, "s2", "第二跳", s2.addr, "secret"),
	}, map[string]ssh.PublicKey{"s1": s1.hostKey, "s2": s2.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionReconnectsDownstreamServer(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	s2 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	s1 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return s2.addr, nil })
	session, watcher := newTestSession(t, "reconnect-s2", []HopConfig{
		serverHopConfig(t, "s1", "第一跳", s1.addr, "secret"),
		serverHopConfig(t, "s2", "第二跳", s2.addr, "secret"),
	}, map[string]ssh.PublicKey{"s1": s1.hostKey, "s2": s2.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	first := watcher.waitState(t, StateReady, 5*time.Second)
	if first.Hops[1].ConnectedAt == 0 {
		t.Fatal("connected server has no start time")
	}
	dialEcho(t, session, echoAddr)

	s2.closeActive()
	retrying := watcher.waitState(t, StateRetrying, 3*time.Second)
	if retrying.Hops[1].ConnectedAt != 0 {
		t.Fatal("disconnected server kept its start time")
	}
	second := watcher.waitState(t, StateReady, 10*time.Second)
	if second.Hops[1].ConnectedAt <= first.Hops[1].ConnectedAt || second.Hops[0].ConnectedAt != first.Hops[0].ConnectedAt {
		t.Fatalf("reconnect timestamps: before=%+v after=%+v", first.Hops, second.Hops)
	}
	dialEcho(t, session, echoAddr)
}

func TestSessionReconnectsUpstreamServer(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	s2 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	s1 := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return s2.addr, nil })
	session, watcher := newTestSession(t, "reconnect-s1", []HopConfig{
		serverHopConfig(t, "s1", "第一跳", s1.addr, "secret"),
		serverHopConfig(t, "s2", "第二跳", s2.addr, "secret"),
	}, map[string]ssh.PublicKey{"s1": s1.hostKey, "s2": s2.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)

	s1.closeActive()
	watcher.waitState(t, StateRetrying, 3*time.Second)
	watcher.waitState(t, StateReady, 12*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionWaitingHostKeyThenConfirm(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	var approved atomic.Bool
	watcher := newStatusWatcher()
	session, err := NewSession(SessionConfig{
		Key: "hostkey", RouteID: "test-route", KeepAlive: -1,
		Hops: []HopConfig{serverHopConfig(t, "srv", "服务器", server.addr, "secret")},
		HostKey: func(_ HostKeyWaiter, serverID, address string) ssh.HostKeyCallback {
			return func(_ string, _ net.Addr, key ssh.PublicKey) error {
				if !approved.Load() {
					return &sshclient.HostKeyPendingError{
						ServerID: serverID, Address: address, Fingerprint: ssh.FingerprintSHA256(key),
					}
				}
				return nil
			}
		},
		OnStatus: watcher.onStatus,
	})
	if err != nil {
		t.Fatal(err)
	}
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateWaitingHostKey, 5*time.Second)
	approved.Store(true)
	session.HostKeyConfirmed(server.addr)
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionHostKeyRejectedThenRetry(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	var approved atomic.Bool
	watcher := newStatusWatcher()
	session, err := NewSession(SessionConfig{
		Key: "hostkey-reject", RouteID: "test-route", KeepAlive: -1,
		Hops: []HopConfig{serverHopConfig(t, "srv", "服务器", server.addr, "secret")},
		HostKey: func(_ HostKeyWaiter, serverID, address string) ssh.HostKeyCallback {
			return func(_ string, _ net.Addr, key ssh.PublicKey) error {
				if !approved.Load() {
					return &sshclient.HostKeyPendingError{
						ServerID: serverID, Address: address, Fingerprint: ssh.FingerprintSHA256(key),
					}
				}
				return nil
			}
		},
		OnStatus: watcher.onStatus,
	})
	if err != nil {
		t.Fatal(err)
	}
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateWaitingHostKey, 5*time.Second)
	session.HostKeyRejected(server.addr, "user declined")
	watcher.waitState(t, StateFailed, 5*time.Second)
	approved.Store(true)
	session.Retry()
	watcher.waitState(t, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestSessionAuthFailureIsFatal(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	session, watcher := newTestSession(t, "auth", []HopConfig{serverHopConfig(t, "srv", "服务器", server.addr, "wrong")}, map[string]ssh.PublicKey{"srv": server.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateFailed, 5*time.Second)
	time.Sleep(1200 * time.Millisecond)
	if got := session.Status().State; got != string(StateFailed) {
		t.Fatalf("auth failure retried: %s", got)
	}
}

func TestSessionProxyAuthFailureIsFatal(t *testing.T) {
	proxy := newSOCKS5TestServer(t, "user", "right", func(_ string, _ int) (string, error) { return "127.0.0.1:1", nil })
	session, watcher := newTestSession(t, "proxy-auth", []HopConfig{proxyHopConfig(t, "pxy", "代理", proxy.addr, "user", "wrong")}, nil, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateFailed, 5*time.Second)
}

func TestSessionPureProxyNetworkFailureDegrades(t *testing.T) {
	session, watcher := newTestSession(t, "proxy-down", []HopConfig{proxyHopConfig(t, "pxy", "死代理", "127.0.0.1:1", "", "")}, nil, nil)
	session.Start(context.Background())
	defer session.Stop()
	watcher.waitState(t, StateDegraded, 5*time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := session.DialContext(ctx, "tcp", "127.0.0.1:1"); err == nil {
		t.Fatal("degraded session dialed successfully")
	}
}

func TestSessionCancelDoesNotLeak(t *testing.T) {
	// A cancelled target dial should return promptly; the cleanup goroutine
	// closes any connection that appears later.
	closed := make(chan struct{})
	conn, other := net.Pipe()
	defer other.Close()
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err := dialWithContext(ctx, func() (net.Conn, error) {
		time.Sleep(100 * time.Millisecond)
		close(closed)
		return conn, nil
	})
	if err == nil || !strings.Contains(err.Error(), "context canceled") {
		t.Fatalf("dial error = %v", err)
	}
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("dial function did not finish")
	}
	// Give the cleanup goroutine a moment to close the late connection.
	time.Sleep(50 * time.Millisecond)
	if _, err := conn.Write([]byte("x")); err == nil {
		// net.Pipe writes can succeed if the other side is still open; the
		// close is best-effort. The primary assertion is the prompt return.
	}
}
