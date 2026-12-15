package route

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/forward"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"golang.org/x/crypto/ssh"
)

func TestServerAndForwardRecoverAfterUnavailableTargetAndRestartedEntry(t *testing.T) {
	echoAddress, closeEcho := newEchoServer(t)
	defer closeEcho()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	targetMapper := func(string, int) (string, error) { return echoAddress, nil }
	target := newSSHTestServerAt(t, "secret", targetMapper, "127.0.0.1:0", signer)
	target.listener.Close()
	entryMapper := func(string, int) (string, error) { return target.addr, nil }
	entry := newSSHTestServerAt(t, "secret", entryMapper, "127.0.0.1:0", signer)
	known := newTestKnownStore()
	if err := known.SetKnownHost(target.addr, target.hostKey.Marshal()); err != nil {
		t.Fatal(err)
	}
	if err := known.SetKnownHost(entry.addr, entry.hostKey.Marshal()); err != nil {
		t.Fatal(err)
	}
	entryConfig := serverHopConfig(t, "entry", "Entry", entry.addr, "secret").Server
	targetConfig := serverHopConfig(t, "target", "Target", target.addr, "secret").Server
	targetConfig.UpstreamRouteID = "entry-route"
	manager := NewManager(sshauth.New(known))
	defer manager.CloseAll()
	manager.SetKeepAlive(0)
	manager.SetSnapshot(NewSnapshot([]Server{entryConfig, targetConfig}, nil,
		[]Route{{ID: "entry-route", Hops: []RouteHop{{Kind: HopServer, ID: "entry"}}}}, nil, nil))
	serverSession, err := manager.AcquireServer("srv:target", "target", nil)
	if err != nil {
		t.Fatal(err)
	}
	forwardSession, err := manager.AcquireServer("fwd:target", "target", nil)
	if err != nil {
		t.Fatal(err)
	}
	host, port := splitHostPort(t, echoAddress)
	listener, err := forward.Start(t.Context(), domain.Forward{
		LocalHost: "127.0.0.1", RemoteHost: host, RemotePort: port,
	}, forwardSession)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	localAddress := listener.Addr().String()
	checkForward := func(ready bool) {
		t.Helper()
		connection, err := net.DialTimeout("tcp", localAddress, time.Second)
		if err != nil {
			t.Fatalf("forward listener was lost: %v", err)
		}
		defer connection.Close()
		connection.SetDeadline(time.Now().Add(2 * time.Second))
		payload := "lifecycle-forward-echo"
		_, writeErr := io.WriteString(connection, payload)
		buffer := make([]byte, len(payload))
		_, readErr := io.ReadFull(connection, buffer)
		if ready && (writeErr != nil || readErr != nil || string(buffer) != payload) {
			t.Fatalf("forward did not recover: write=%v read=%v response=%q", writeErr, readErr, buffer)
		}
		if !ready && readErr == nil {
			t.Fatal("forward passed traffic while its server was unavailable")
		}
	}
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateRetrying, 5*time.Second)
	}
	checkForward(false)
	newSSHTestServerAt(t, "secret", targetMapper, target.addr, signer)
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateReady, 12*time.Second)
	}
	checkForward(true)

	entry.listener.Close()
	entry.closeActive()
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateRetrying, 5*time.Second)
	}
	checkForward(false)
	restartedEntry := newSSHTestServerAt(t, "secret", entryMapper, entry.addr, signer)
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateReady, 12*time.Second)
	}
	checkForward(true)
	manager.mu.Lock()
	serverReferences := manager.sessions["srv:target"].refs
	forwardReferences := manager.sessions["fwd:target"].refs
	manager.mu.Unlock()
	if serverReferences != 1 || forwardReferences != 1 {
		t.Fatalf("recovery accumulated session references: server=%d forward=%d", serverReferences, forwardReferences)
	}

	manager.SetServerDisabled("entry", true)
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateRetrying, 5*time.Second)
	}
	acceptsBefore := restartedEntry.accepts.Load()
	time.Sleep(2 * initialRetryDelay)
	if restartedEntry.accepts.Load() != acceptsBefore {
		t.Fatal("manually stopped entry reconnected during automatic retries")
	}
	checkForward(false)
	manager.Release("srv:target")
	manager.Release("fwd:target")
	manager.SetServerDisabled("entry", false)
	serverSession.Retry()
	forwardSession.Retry()
	for _, session := range []*Session{serverSession, forwardSession} {
		waitManagerState(t, session, StateStopped, time.Second)
	}
	if statuses := manager.Statuses(); len(statuses) != 0 {
		t.Fatalf("released sessions remained registered: %+v", statuses)
	}
	if restartedEntry.accepts.Load() != acceptsBefore {
		t.Fatal("released session revived after its entry became available")
	}
	select {
	case <-listener.Done():
		t.Fatal("transient outages closed the forward listener")
	default:
	}
}
