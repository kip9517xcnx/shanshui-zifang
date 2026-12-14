package torruntime

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/textproto"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/cretz/bine/control"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
)

// Client owns a Tor process and its upstream proxy for one route session.
// Tor's guard selection and consensus survive restarts of that session.
type Client struct {
	socks        chain.SOCKS5
	cmd          *exec.Cmd
	proxy        *httpproxy.Proxy
	socket       net.Conn
	controller   *control.Conn
	done         chan struct{}
	exitErr      error
	lastWarning  string
	closeOnce    sync.Once
	controlFile  string
	controlAddr  string
	temporaryDir string
}

func (c *Client) Done() <-chan struct{} { return c.done }
func (c *Client) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	select {
	case <-c.done:
		return nil, fmt.Errorf("Tor 连接已关闭")
	default:
	}
	return c.socks.DialContext(ctx, network, address)
}

// Start waits until Tor reports a usable circuit. All relay connections use
// the supplied preceding hop, including directory downloads and retries.
func Start(ctx context.Context, directory, stateRoot, key string, upstream chain.Dialer, temporary bool, onProgress func(int, string)) (*Client, error) {
	if upstream == nil {
		return nil, fmt.Errorf("Tor 缺少入口链路")
	}
	if err := Check(directory); err != nil {
		return nil, domain.NewError(domain.ErrConfig, "Tor", err)
	}
	// Each running session owns its guard state. Diagnostics use a temporary directory.
	stateDir := filepath.Join(stateRoot, fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
	if temporary {
		if err := os.MkdirAll(stateRoot, 0700); err != nil {
			return nil, err
		}
		var err error
		stateDir, err = os.MkdirTemp(stateRoot, "diagnose-")
		if err != nil {
			return nil, err
		}
		defer func() {
			if temporary {
				_ = os.RemoveAll(stateDir)
			}
		}()
	} else if err := os.MkdirAll(stateDir, 0700); err != nil {
		return nil, err
	}
	// Use a fresh control filename even when reusing a saved guard state.
	controlFile, err := os.CreateTemp(stateDir, "control-port-")
	if err != nil {
		return nil, err
	}
	controlFile.Close()
	defer os.Remove(controlFile.Name())
	var secret [24]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return nil, err
	}
	password := hex.EncodeToString(secret[:])
	auth := "tor:" + password
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	proxy := httpproxy.New(httpproxy.Options{Dialer: upstream, Allow: func(string) bool { return true }, Username: "tor", Password: password})
	c := &Client{proxy: proxy, done: make(chan struct{}), controlFile: controlFile.Name()}
	// An empty explicit torrc avoids inheriting system-wide proxy or listener settings.
	torrc := filepath.Join(stateDir, "torrc")
	if err := os.WriteFile(torrc, nil, 0600); err != nil {
		listener.Close()
		return nil, err
	}
	proxyAddr := listener.Addr().String()
	args := []string{"-f", torrc, "--DataDirectory", stateDir, "--ClientOnly", "1", "--SocksPort", "auto", "--ControlPort", "auto", "--ControlPortWriteToFile", controlFile.Name(), "--CookieAuthentication", "1", "--HTTPSProxy", proxyAddr, "--HTTPSProxyAuthenticator", auth, "--HTTPProxy", proxyAddr, "--HTTPProxyAuthenticator", auth, "--GeoIPFile", filepath.Join(directory, "data", "geoip"), "--GeoIPv6File", filepath.Join(directory, "data", "geoip6"), "--__OwningControllerProcess", strconv.Itoa(os.Getpid())}
	c.cmd = exec.Command(filepath.Join(directory, "tor", "tor.exe"), args...)
	out, err := c.cmd.StdoutPipe()
	if err != nil {
		listener.Close()
		return nil, err
	}
	c.cmd.Stderr = c.cmd.Stdout
	c.cmd.Dir = directory
	hideWindow(c.cmd)
	if err := c.cmd.Start(); err != nil {
		listener.Close()
		return nil, fmt.Errorf("启动 Tor 失败：%w", err)
	}
	go func() { _ = proxy.Serve(listener) }()
	go func() {
		scanner := bufio.NewScanner(out)
		for scanner.Scan() {
			line := scanner.Text()
			if _, warning, ok := strings.Cut(line, "[warn] "); ok {
				if !strings.Contains(warning, "deprecated") {
					c.lastWarning = warning
				}
			} else if _, message, ok := strings.Cut(line, "[err] "); ok {
				if c.lastWarning == "" {
					c.lastWarning = message
				}
			}
		}
		_, _ = io.Copy(io.Discard, out)
		c.exitErr = c.cmd.Wait()
		close(c.done)
	}()
	bootCtx, cancel := context.WithTimeout(ctx, 100*time.Second)
	defer cancel()
	if err := c.bootstrap(bootCtx, onProgress); err != nil {
		c.Close()
		return nil, err
	}
	if temporary {
		c.temporaryDir = stateDir
		temporary = false
	}
	return c, nil
}

func loopbackAddress(address string) bool {
	ep, err := netip.ParseAddrPort(address)
	return err == nil && ep.Addr().IsLoopback() && ep.Port() != 0
}

type bootstrapPhase struct {
	percent int
	detail  string
}

var phaseFields = regexp.MustCompile(`([A-Z]+)=("([^"\\]|\\.)*"|[^ ]+)`)

func parseBootstrap(value string) (bootstrapPhase, bool) {
	fields := make(map[string]string)
	for _, m := range phaseFields.FindAllStringSubmatch(value, -1) {
		v := m[2]
		if strings.HasPrefix(v, "\"") {
			v, _ = strconv.Unquote(v)
		}
		fields[m[1]] = v
	}
	p, err := strconv.Atoi(fields["PROGRESS"])
	if err != nil || p < 0 || p > 100 {
		return bootstrapPhase{}, false
	}
	detail := fields["SUMMARY"]
	switch fields["TAG"] {
	case "starting":
		detail = "正在启动"
	case "conn_proxy":
		detail = "正在连接上游代理"
	case "conn_done_proxy":
		detail = "已连接上游代理"
	case "conn":
		detail = "正在连接中继"
	case "conn_done":
		detail = "已连接中继"
	case "handshake":
		detail = "正在与中继握手"
	case "handshake_done":
		detail = "中继握手完成"
	case "done":
		detail = "线路已建立"
	}
	reason := fields["WARNING"]
	if reason == "" {
		reason = fields["REASON"]
	}
	switch strings.ToLower(reason) {
	case "unexpected eof while reading":
		reason = "读取数据时连接意外中断（" + reason + "）"
	case "tls connection closed":
		reason = "TLS 连接已关闭（" + reason + "）"
	}
	if detail == "" {
		detail = reason
	} else if reason != "" {
		detail += " · " + reason
	}
	return bootstrapPhase{p, detail}, true
}

func (c *Client) bootstrap(ctx context.Context, onProgress func(int, string)) (err error) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	last := bootstrapPhase{percent: -1}
	var stopContext func() bool
	defer func() {
		if stopContext != nil {
			stopContext()
		}
		// A deadline also closes the controller socket. Keep the last Tor phase
		// when that wakes an in-flight GETINFO or authentication call.
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			stage := fmt.Sprintf("%d%%", max(0, last.percent))
			if last.detail != "" {
				stage += " · " + last.detail
			}
			err = fmt.Errorf("Tor 建立线路超时（%s），请检查入口链路", stage)
		} else if ctx.Err() != nil {
			err = ctx.Err()
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.done:
			if c.exitErr != nil {
				if c.lastWarning != "" {
					return fmt.Errorf("Tor 进程退出：%s（%w）", c.lastWarning, c.exitErr)
				}
				return fmt.Errorf("Tor 进程退出：%w", c.exitErr)
			}
			return fmt.Errorf("Tor 进程已退出")
		case <-tick.C:
		}
		if c.controller == nil {
			raw, err := os.ReadFile(c.controlFile)
			if err != nil {
				return err
			}
			addr, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "PORT=")
			if !ok || !loopbackAddress(addr) {
				continue
			}
			var d net.Dialer
			conn, err := d.DialContext(ctx, "tcp", addr)
			if err != nil {
				continue
			}
			c.socket = conn
			c.controlAddr = addr
			stopContext = context.AfterFunc(ctx, func() { _ = conn.Close() })
			c.controller = control.NewConn(textproto.NewConn(conn))
			conn.SetDeadline(time.Now().Add(15 * time.Second))
			if err := c.controller.Authenticate(""); err != nil {
				return fmt.Errorf("Tor 控制端认证失败：%w", err)
			}
		}
		c.socket.SetDeadline(time.Now().Add(15 * time.Second))
		info, err := c.controller.GetInfo("status/bootstrap-phase", "status/circuit-established", "net/listeners/socks")
		if err != nil {
			return fmt.Errorf("读取 Tor 连接状态失败：%w", err)
		}
		var addr string
		var established bool
		for _, kv := range info {
			switch kv.Key {
			case "status/bootstrap-phase":
				if phase, ok := parseBootstrap(kv.Val); ok && phase != last {
					last = phase
					if onProgress != nil {
						onProgress(phase.percent, phase.detail)
					}
				}
			case "status/circuit-established":
				established = kv.Val == "1"
			case "net/listeners/socks":
				addr = strings.Trim(kv.Val, "\"")
			}
		}
		if last.percent == 100 && established && loopbackAddress(addr) {
			// Tor may need to build an additional circuit, especially for onion services.
			c.socks = chain.SOCKS5{Base: chain.Direct{}, ProxyAddr: addr, HandshakeTimeout: chain.TorSOCKSHandshakeTimeout}
			c.socket.SetDeadline(time.Time{})
			return nil
		}
	}
}

func (c *Client) Close() {
	c.closeOnce.Do(func() {
		// Give Tor a chance to save its guards before stopping the instance.
		if c.controller != nil {
			c.socket.SetDeadline(time.Now().Add(time.Second))
			_ = c.controller.Signal("SHUTDOWN")
			_ = c.socket.Close()
		} else {
			_ = c.cmd.Process.Kill()
		}
		_ = c.proxy.Close()
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
			_ = c.cmd.Process.Kill()
			<-c.done
		}
		if c.temporaryDir != "" {
			_ = os.RemoveAll(c.temporaryDir)
		}
	})
}
