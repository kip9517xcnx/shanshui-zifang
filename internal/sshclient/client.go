package sshclient

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"golang.org/x/crypto/ssh"
)

type Config struct {
	Target          domain.SSHTarget
	Auth            domain.Auth
	HostKeyCallback ssh.HostKeyCallback
	Dialer          chain.Dialer
	Timeout         time.Duration
	// KeepAlive is the interval for keepalive@openssh.com. Zero uses 30s;
	// a negative value disables keepalive.
	KeepAlive time.Duration
}

func Connect(ctx context.Context, cfg Config) (*ssh.Client, error) {
	if cfg.Target.Host == "" || cfg.Target.Port <= 0 || cfg.Target.User == "" {
		return nil, domain.NewError(domain.ErrConfig, "ssh target", fmt.Errorf("host, port and user are required"))
	}
	if cfg.HostKeyCallback == nil {
		return nil, domain.NewError(domain.ErrConfig, "ssh host key callback", fmt.Errorf("host key verification is required"))
	}

	var authMethods []ssh.AuthMethod
	if cfg.Auth.Password != "" {
		authMethods = append(authMethods, ssh.Password(cfg.Auth.Password))
	}
	if len(cfg.Auth.PrivateKey) > 0 {
		var (
			signer ssh.Signer
			err    error
		)
		if len(cfg.Auth.Passphrase) > 0 {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(cfg.Auth.PrivateKey, cfg.Auth.Passphrase)
		} else {
			signer, err = ssh.ParsePrivateKey(cfg.Auth.PrivateKey)
		}
		if err != nil {
			return nil, domain.NewError(domain.ErrConfig, "parse private key", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if len(authMethods) == 0 {
		return nil, domain.NewError(domain.ErrConfig, "ssh auth", fmt.Errorf("no password or private key"))
	}

	dialer := cfg.Dialer
	if dialer == nil {
		dialer = chain.Direct{}
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	conn, err := dialer.DialContext(dialCtx, "tcp", cfg.Target.Address())
	if err != nil {
		return nil, wrapDialError(ctx, err)
	}
	if deadline, ok := dialCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	clientConfig := &ssh.ClientConfig{
		User: cfg.Target.User,
		Auth: authMethods,
		HostKeyCallback: func(hostname string, remote net.Addr, key ssh.PublicKey) error {
			if err := cfg.HostKeyCallback(hostname, remote, key); err != nil {
				return domain.NewError(domain.ErrHostKey, "host key", err)
			}
			return nil
		},
		Timeout: timeout,
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, cfg.Target.Address(), clientConfig)
	if err != nil {
		conn.Close()
		return nil, wrapHandshakeError(ctx, err)
	}
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(sshConn, chans, reqs)
	startKeepAlive(client, cfg.KeepAlive)
	return client, nil
}

func startKeepAlive(client *ssh.Client, interval time.Duration) {
	if client == nil || interval < 0 {
		return
	}
	if interval == 0 {
		interval = 30 * time.Second
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for range ticker.C {
			done := make(chan error, 1)
			go func() {
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				done <- err
			}()
			select {
			case err := <-done:
				if err != nil {
					_ = client.Close()
					return
				}
			case <-time.After(10 * time.Second):
				_ = client.Close()
				return
			}
		}
	}()
}

func wrapDialError(ctx context.Context, err error) error {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		return err
	}
	if ctx.Err() != nil {
		return domain.NewError(domain.ErrCancelled, "ssh dial", ctx.Err())
	}
	return domain.NewError(domain.ErrNetwork, "ssh dial", err)
}

func wrapHandshakeError(ctx context.Context, err error) error {
	var domainErr *domain.Error
	if errors.As(err, &domainErr) {
		return err
	}
	if ctx.Err() != nil {
		return domain.NewError(domain.ErrCancelled, "ssh handshake", ctx.Err())
	}
	message := strings.ToLower(err.Error())
	switch {
	case strings.Contains(message, "unable to authenticate"),
		strings.Contains(message, "no supported methods"),
		strings.Contains(message, "permission denied"):
		return domain.NewError(domain.ErrAuth, "ssh handshake", err)
	case strings.Contains(message, "handshake failed"):
		return domain.NewError(domain.ErrNetwork, "ssh handshake", err)
	default:
		return domain.NewError(domain.ErrNetwork, "ssh handshake", err)
	}
}

// ClientDialer exposes an established SSH client as a chain.Dialer. This is
// how an existing tunnel is reused as an entry hop for another tunnel.
type ClientDialer struct {
	Client *ssh.Client
}

func (d *ClientDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if d == nil || d.Client == nil {
		return nil, domain.NewError(domain.ErrConfig, "ssh tunnel dialer", fmt.Errorf("client is nil"))
	}
	type result struct {
		conn net.Conn
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		conn, err := d.Client.Dial(network, address)
		ch <- result{conn: conn, err: err}
	}()
	select {
	case <-ctx.Done():
		// The SSH library has no cancellable Dial. Wait for the in-flight call
		// in the background and close any connection it eventually returns so a
		// cancelled dial cannot leak an SSH channel.
		go func() {
			result := <-ch
			if result.conn != nil {
				_ = result.conn.Close()
			}
		}()
		return nil, domain.NewError(domain.ErrCancelled, "ssh tunnel dial", ctx.Err())
	case result := <-ch:
		if result.err != nil {
			return nil, domain.NewError(domain.ErrNetwork, "ssh tunnel dial", result.err)
		}
		return result.conn, nil
	}
}
