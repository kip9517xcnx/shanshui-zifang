package desktop

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"golang.org/x/crypto/ssh"
)

type terminalTestStream struct {
	ctx       context.Context
	frames    chan []byte
	sendError error
}

func (s *terminalTestStream) Context() context.Context { return s.ctx }
func (s *terminalTestStream) Send(frame []byte) error {
	if s.sendError != nil {
		return s.sendError
	}
	select {
	case <-s.ctx.Done():
		return s.ctx.Err()
	case s.frames <- append([]byte(nil), frame...):
		return nil
	}
}
func (s *terminalTestStream) Receive() ([]byte, error) {
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}

type terminalSSHFixture struct {
	app         *desktopApp
	manager     *route.Manager
	auth        *sshauth.Service
	address     string
	attempts    atomic.Int32
	connections sync.WaitGroup
	listener    net.Listener
	key         ssh.PublicKey
}

func newTerminalSSHFixture(t *testing.T, password string, trusted bool, failFirst bool) *terminalSSHFixture {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		listener.Close()
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	server := route.Server{ID: "terminal-fixture", Name: "Terminal fixture", Host: host, Port: port, User: "fixture", AuthType: route.AuthPassword, Password: password}
	if err := store.PutServer(server); err != nil {
		t.Fatal(err)
	}
	if trusted {
		if err := store.SetKnownHost(listener.Addr().String(), signer.PublicKey().Marshal()); err != nil {
			t.Fatal(err)
		}
	}
	auth := sshauth.New(store)
	manager := route.NewManager(auth)
	manager.SetSnapshot(route.NewSnapshot([]route.Server{server}, nil, nil, nil, nil))
	fixture := &terminalSSHFixture{manager: manager, auth: auth, address: listener.Addr().String(), listener: listener, key: signer.PublicKey()}
	fixture.app = &desktopApp{routeManager: manager, store: store, sshauth: auth}
	serverConfig := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if string(password) != "fixture-password" {
			return nil, errors.New("fixture authentication rejected")
		}
		return nil, nil
	}}
	serverConfig.AddHostKey(signer)
	acceptDone := make(chan struct{})
	t.Cleanup(func() {
		listener.Close()
		<-acceptDone
		manager.CloseAll()
		fixture.connections.Wait()
	})
	go func() {
		defer close(acceptDone)
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			fixture.connections.Add(1)
			go func() {
				defer fixture.connections.Done()
				defer connection.Close()
				if fixture.attempts.Add(1) == 1 && failFirst {
					return
				}
				sshConnection, channels, requests, err := ssh.NewServerConn(connection, serverConfig)
				if err != nil {
					return
				}
				defer sshConnection.Close()
				go ssh.DiscardRequests(requests)
				for pending := range channels {
					if pending.ChannelType() != "session" {
						pending.Reject(ssh.UnknownChannelType, "fixture session only")
						continue
					}
					channel, requests, err := pending.Accept()
					if err != nil {
						return
					}
					for request := range requests {
						switch request.Type {
						case "pty-req":
							request.Reply(true, nil)
						case "shell":
							request.Reply(true, nil)
							fmt.Fprint(channel, "fixture shell ready\r\n")
							channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
							channel.Close()
						default:
							request.Reply(false, nil)
						}
					}
				}
			}()
		}
	}()
	return fixture
}

func newTerminalTestStream(t *testing.T) (*terminalTestStream, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return &terminalTestStream{ctx: ctx, frames: make(chan []byte, 64)}, cancel
}

func terminalResult(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(8 * time.Second):
		t.Fatal("terminal did not finish within test deadline")
		return nil
	}
}

func terminalWaitFrame(t *testing.T, stream *terminalTestStream, kind byte) string {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case frame := <-stream.frames:
			if len(frame) > 0 && frame[0] == kind {
				return string(frame[1:])
			}
		case <-deadline.C:
			t.Fatalf("terminal frame %d was not received", kind)
			return ""
		}
	}
}

func TestTerminalInitialConnectionRetries(t *testing.T) {
	fixture := newTerminalSSHFixture(t, "fixture-password", true, true)
	stream, _ := newTerminalTestStream(t)
	result := make(chan error, 1)
	go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
	if err := terminalResult(t, result); err != nil {
		t.Fatalf("temporary failure ended initial terminal connection: %v", err)
	}
	var status, output string
	ready := false
	for len(stream.frames) > 0 {
		frame := <-stream.frames
		switch frame[0] {
		case terminalStatus:
			status += string(frame[1:])
		case terminalReady:
			ready = true
		case terminalOutput:
			output += string(frame[1:])
		}
	}
	if !strings.Contains(status, "自动重试") || !ready || !strings.Contains(output, "fixture shell ready") {
		t.Fatalf("retry did not reach shell through normal terminal frames: status=%q ready=%t output=%q", status, ready, output)
	}
	if fixture.attempts.Load() != 2 {
		t.Fatalf("connection attempts = %d, want first failure and one retry", fixture.attempts.Load())
	}
	if len(fixture.manager.Statuses()) != 0 {
		t.Fatal("completed terminal session was not released")
	}
}

func TestTerminalCancelInitialWaitReleasesOnlyItsSession(t *testing.T) {
	fixture := newTerminalSSHFixture(t, "fixture-password", true, false)
	fixture.manager.SetServerDisabled("terminal-fixture", true)
	panel, err := fixture.manager.AcquireServer("srv:terminal-fixture", "terminal-fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, cancel := newTerminalTestStream(t)
	result := make(chan error, 1)
	go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
	if message := terminalWaitFrame(t, stream, terminalStatus); !strings.Contains(message, "自动重试") || !strings.Contains(message, "服务器已停止") {
		t.Fatalf("stopped entry did not remain waiting: %q", message)
	}
	time.Sleep(1100 * time.Millisecond)
	if fixture.attempts.Load() != 0 {
		t.Fatal("stopped server was dialed while terminal waited")
	}
	cancel()
	if err := terminalResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error = %v", err)
	}
	statuses := fixture.manager.Statuses()
	if len(statuses) != 1 || statuses["srv:terminal-fixture"].State != string(route.StateRetrying) {
		t.Fatalf("terminal cancellation changed another owner's session: %+v", statuses)
	}
	if panel.Status().State == string(route.StateStopped) {
		t.Fatal("panel session was released with terminal")
	}
}

func TestTerminalInitialAuthenticationFailureEnds(t *testing.T) {
	fixture := newTerminalSSHFixture(t, "wrong-password", true, false)
	stream, _ := newTerminalTestStream(t)
	result := make(chan error, 1)
	go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
	if err := terminalResult(t, result); err == nil || !strings.Contains(err.Error(), "auth") {
		t.Fatalf("authentication error = %v", err)
	}
	if fixture.attempts.Load() != 1 || len(fixture.manager.Statuses()) != 0 {
		t.Fatal("authentication failure retried or retained terminal session")
	}
}

func TestTerminalHostKeyConfirmation(t *testing.T) {
	for _, accepted := range []bool{false, true} {
		t.Run(fmt.Sprintf("accepted=%t", accepted), func(t *testing.T) {
			fixture := newTerminalSSHFixture(t, "fixture-password", false, false)
			stream, _ := newTerminalTestStream(t)
			result := make(chan error, 1)
			go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
			if message := terminalWaitFrame(t, stream, terminalStatus); !strings.Contains(message, "请在主窗口确认主机指纹") {
				t.Fatalf("host-key prompt = %q", message)
			}
			var err error
			if accepted {
				err = fixture.auth.Confirm(fixture.address, ssh.FingerprintSHA256(fixture.key))
			} else {
				err = fixture.auth.Reject(fixture.address, "fixture rejection")
			}
			if err != nil {
				t.Fatal(err)
			}
			err = terminalResult(t, result)
			if accepted && err != nil {
				t.Fatalf("confirmed terminal = %v", err)
			}
			if !accepted && (err == nil || !strings.Contains(err.Error(), "主机指纹未获确认")) {
				t.Fatalf("rejected key error = %v", err)
			}
			if len(fixture.manager.Statuses()) != 0 {
				t.Fatal("host-key completion retained terminal session")
			}
		})
	}
}

func TestTerminalStoppedRouteEndsInitialWait(t *testing.T) {
	fixture := newTerminalSSHFixture(t, "fixture-password", true, false)
	fixture.manager.SetServerDisabled("terminal-fixture", true)
	stream, _ := newTerminalTestStream(t)
	result := make(chan error, 1)
	go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
	terminalWaitFrame(t, stream, terminalStatus)
	fixture.manager.CloseAll()
	if err := terminalResult(t, result); err == nil || !strings.Contains(err.Error(), "SSH 连接已停止") {
		t.Fatalf("stopped route error=%v", err)
	}
	if len(fixture.manager.Statuses()) != 0 {
		t.Fatal("stopped route retained terminal session")
	}
}

func TestTerminalRetryStatusSendFailureReleasesSession(t *testing.T) {
	fixture := newTerminalSSHFixture(t, "fixture-password", true, true)
	stream, _ := newTerminalTestStream(t)
	stream.sendError = errors.New("fixture closed status stream")
	result := make(chan error, 1)
	go func() { result <- fixture.app.serveTerminal(stream, nil, "terminal-fixture", 24, 80) }()
	if err := terminalResult(t, result); !errors.Is(err, stream.sendError) {
		t.Fatalf("status send error=%v", err)
	}
	if len(fixture.manager.Statuses()) != 0 || fixture.attempts.Load() != 1 {
		t.Fatal("closed stream kept retrying or retained terminal session")
	}
}
