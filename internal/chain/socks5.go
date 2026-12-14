package chain

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
)

// TorSOCKSHandshakeTimeout is the negotiation budget for SOCKS connections carried over Tor.
// A caller's earlier deadline still applies.
const TorSOCKSHandshakeTimeout = 30 * time.Second

// SOCKS5 is an entry-chain hop. It first dials its proxy through Base, then
// performs RFC 1928/1929 negotiation for the requested target.
type SOCKS5 struct {
	Base      Dialer
	ProxyAddr string
	Username  string
	Password  string
	// HandshakeTimeout bounds the SOCKS negotiation and target connection.
	HandshakeTimeout time.Duration
}

// SOCKS5ReplyError is a rejected CONNECT request at one SOCKS5 hop.
type SOCKS5ReplyError struct {
	Code byte
}

func (e *SOCKS5ReplyError) Error() string {
	return fmt.Sprintf("proxy rejected request: 0x%02x (%s)", e.Code, socks5ReplyText(e.Code))
}

func socks5ReplyText(code byte) string {
	switch code {
	case 0x01:
		return "general failure"
	case 0x02:
		return "connection not allowed by ruleset"
	case 0x03:
		return "network unreachable"
	case 0x04:
		return "host unreachable"
	case 0x05:
		return "connection refused"
	case 0x06:
		return "TTL expired"
	case 0x07:
		return "command not supported"
	case 0x08:
		return "address type not supported"
	default:
		return "unknown reply"
	}
}

func (s *SOCKS5) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if s.ProxyAddr == "" {
		return nil, domain.NewError(domain.ErrConfig, "socks5 proxy address", fmt.Errorf("empty address"))
	}
	base := s.Base
	if base == nil {
		// Only a first-hop proxy may omit Base; the route builder enforces
		// non-nil Base for every later hop.
		base = Direct{}
	}
	conn, err := base.DialContext(ctx, "tcp", s.ProxyAddr)
	if err != nil {
		return nil, domain.NewError(domain.ErrNetwork, "dial socks5 proxy", err)
	}
	stop := watchContext(ctx, conn, s.HandshakeTimeout)
	defer stop()

	setHandshakeDeadline(conn, ctx, s.HandshakeTimeout)
	if err := s.handshake(conn, address); err != nil {
		conn.Close()
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return conn, nil
}

// Probe performs the greeting and authentication (not CONNECT) so a
// route can verify that its final proxy is reachable and its credentials work
// without touching an external target.
func (s *SOCKS5) Probe(ctx context.Context) error {
	if s.ProxyAddr == "" {
		return domain.NewError(domain.ErrConfig, "socks5 probe", fmt.Errorf("empty address"))
	}
	base := s.Base
	if base == nil {
		base = Direct{}
	}
	conn, err := base.DialContext(ctx, "tcp", s.ProxyAddr)
	if err != nil {
		return domain.NewError(domain.ErrNetwork, "probe socks5 proxy", err)
	}
	defer conn.Close()
	stop := watchContext(ctx, conn, s.HandshakeTimeout)
	defer stop()
	setHandshakeDeadline(conn, ctx, s.HandshakeTimeout)
	return s.negotiate(conn)
}

func watchContext(ctx context.Context, conn net.Conn, timeout time.Duration) func() {
	stop := make(chan struct{})
	var stopped atomic.Bool
	timer := time.AfterFunc(handshakeTimeout(ctx, timeout), func() {
		if !stopped.Load() {
			_ = conn.Close()
		}
	})
	go func() {
		select {
		case <-ctx.Done():
			if !stopped.Load() {
				_ = conn.Close()
			}
		case <-stop:
		}
	}()
	return func() {
		stopped.Store(true)
		timer.Stop()
		close(stop)
	}
}

func handshakeTimeout(ctx context.Context, timeout time.Duration) time.Duration {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining < timeout {
			timeout = remaining
		}
	}
	if timeout <= 0 {
		return time.Millisecond
	}
	return timeout
}

// setHandshakeDeadline is best-effort: SSH channels (used when a SOCKS5 hop is
// reached through a Server) do not support deadlines. The context watcher and
// its timer close the connection instead.
func setHandshakeDeadline(conn net.Conn, ctx context.Context, timeout time.Duration) {
	_ = conn.SetDeadline(time.Now().Add(handshakeTimeout(ctx, timeout)))
}

func (s *SOCKS5) handshake(conn net.Conn, target string) error {
	if err := s.negotiate(conn); err != nil {
		return err
	}
	return s.connect(conn, target)
}

func (s *SOCKS5) negotiate(conn net.Conn) error {
	methods := []byte{0x00}
	if s.Username != "" || s.Password != "" {
		methods = append(methods, 0x02)
	}
	greeting := append([]byte{0x05, byte(len(methods))}, methods...)
	if _, err := conn.Write(greeting); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 greeting", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 method reply", err)
	}
	if reply[0] != 0x05 {
		return domain.NewError(domain.ErrNetwork, "socks5 version", fmt.Errorf("unexpected version %d", reply[0]))
	}
	switch reply[1] {
	case 0x00:
		return nil
	case 0x02:
		return s.authenticate(conn)
	default:
		return domain.NewError(domain.ErrAuth, "socks5 method", fmt.Errorf("proxy requires unsupported auth method 0x%02x", reply[1]))
	}
}

func (s *SOCKS5) connect(conn net.Conn, target string) error {
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return domain.NewError(domain.ErrConfig, "socks5 target", err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return domain.NewError(domain.ErrConfig, "socks5 target port", fmt.Errorf("invalid port %q", portText))
	}

	request := []byte{0x05, 0x01, 0x00} // CONNECT, reserved
	if ip := net.ParseIP(host); ip != nil {
		if ip4 := ip.To4(); ip4 != nil {
			request = append(request, 0x01)
			request = append(request, ip4...)
		} else {
			request = append(request, 0x04)
			request = append(request, ip.To16()...)
		}
	} else {
		if len(host) == 0 || len(host) > 255 {
			return domain.NewError(domain.ErrConfig, "socks5 target host", fmt.Errorf("invalid host length"))
		}
		request = append(request, 0x03, byte(len(host)))
		request = append(request, []byte(host)...)
	}
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	request = append(request, portBytes[:]...)
	if _, err := conn.Write(request); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 connect request", err)
	}

	head := make([]byte, 4)
	if _, err := io.ReadFull(conn, head); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 connect reply", err)
	}
	if head[0] != 0x05 {
		return domain.NewError(domain.ErrNetwork, "socks5 connect reply", fmt.Errorf("unexpected version %d", head[0]))
	}
	if head[1] != 0x00 {
		return domain.NewError(domain.ErrNetwork, "socks5 connect", &SOCKS5ReplyError{Code: head[1]})
	}
	// Consume the bound address so the stream starts at the target payload.
	switch head[3] {
	case 0x01:
		_, err = io.CopyN(io.Discard, conn, 4+2)
	case 0x04:
		_, err = io.CopyN(io.Discard, conn, 16+2)
	case 0x03:
		length := make([]byte, 1)
		if _, err = io.ReadFull(conn, length); err == nil {
			_, err = io.CopyN(io.Discard, conn, int64(length[0])+2)
		}
	default:
		err = fmt.Errorf("unknown address type 0x%02x", head[3])
	}
	if err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 bound address", err)
	}
	return nil
}

func (s *SOCKS5) authenticate(conn net.Conn) error {
	user := []byte(s.Username)
	pass := []byte(s.Password)
	if len(user) > 255 || len(pass) > 255 {
		return domain.NewError(domain.ErrConfig, "socks5 credentials", fmt.Errorf("username/password too long"))
	}
	auth := []byte{0x01, byte(len(user))}
	auth = append(auth, user...)
	auth = append(auth, byte(len(pass)))
	auth = append(auth, pass...)
	if _, err := conn.Write(auth); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 auth request", err)
	}
	reply := make([]byte, 2)
	if _, err := io.ReadFull(conn, reply); err != nil {
		return domain.NewError(domain.ErrNetwork, "socks5 auth reply", err)
	}
	if reply[0] != 0x01 || reply[1] != 0x00 {
		return domain.NewError(domain.ErrAuth, "socks5 auth", fmt.Errorf("proxy authentication failed"))
	}
	return nil
}
