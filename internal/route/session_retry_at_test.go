package route

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func newRetryTestSession(t *testing.T) *Session {
	return newRetryTestSessionWithGate(t, nil)
}

func newRetryTestSessionWithGate(t *testing.T, allowed func(string) bool) *Session {
	t.Helper()
	session, err := NewSession(SessionConfig{
		Key: "retry-test", RouteID: "route-test",
		ServerAllowed: allowed,
		Hops: []HopConfig{{
			Kind: HopServer, ID: "s1", Name: "s1", Address: "127.0.0.1:1",
			Server: Server{ID: "s1", Host: "127.0.0.1", Port: 1, User: "u", AuthType: AuthPassword, Password: "x"},
		}},
		HostKey: func(HostKeyWaiter, string, string) ssh.HostKeyCallback {
			return func(string, net.Addr, ssh.PublicKey) error { return nil }
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return session
}

// The UI needs a real countdown: while retrying, the status carries the next
// attempt time, and every other state clears it.
func TestSessionRetryAtCountdown(t *testing.T) {
	session := newRetryTestSession(t)
	session.setRetrying(errors.New("boom"), 5*time.Second)
	status := session.Status()
	if status.State != string(StateRetrying) {
		t.Fatalf("state = %s, want retrying", status.State)
	}
	if status.RetryAt == 0 {
		t.Fatal("retrying status has no retryAt")
	}
	remaining := time.Until(time.UnixMilli(status.RetryAt))
	if remaining < 4*time.Second || remaining > 6*time.Second {
		t.Fatalf("retryAt remaining = %v, want about 5s", remaining)
	}
	if status.RetryCount != 1 {
		t.Fatalf("retryCount = %d, want 1", status.RetryCount)
	}
	session.setRetrying(errors.New("again"), time.Second)
	if got := session.Status().RetryCount; got != 2 {
		t.Fatalf("retryCount = %d, want 2", got)
	}
	session.setState(StateReady, nil)
	if got := session.Status().RetryCount; got != 0 {
		t.Fatalf("retryCount after ready = %d, want 0", got)
	}
	if got := session.Status().RetryAt; got != 0 {
		t.Fatalf("retryAt after connecting = %d, want 0", got)
	}
}

// Stopping during a retry must cancel the backoff loop immediately.
func TestSessionStopCancelsRetry(t *testing.T) {
	session := newRetryTestSession(t)
	session.Start(context.Background())
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		state := session.Status().State
		if state == string(StateRetrying) || state == string(StateFailed) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if state := session.Status().State; state != string(StateRetrying) && state != string(StateFailed) {
		t.Fatalf("state before stop = %s, want retrying or failed", state)
	}
	session.Stop()
	if got := session.Status().State; got != string(StateStopped) {
		t.Fatalf("state after stop = %s, want stopped", got)
	}
}

// A stopped server gates every session that traverses it, regardless of how
// many SSH connections those sessions would otherwise open.
func TestSessionServerDisabledGate(t *testing.T) {
	session := newRetryTestSessionWithGate(t, func(string) bool { return false })
	session.Start(context.Background())
	defer session.Stop()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		status := session.Status()
		if status.State == string(StateRetrying) && strings.Contains(status.Error, "服务器已停止") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session did not report the stopped server: %+v", session.Status())
}

func TestManagerServerGate(t *testing.T) {
	manager := NewManager(nil)
	if !manager.serverAllowed("s1") {
		t.Fatal("server must be allowed by default")
	}
	manager.SetServerDisabled("s1", true)
	if manager.serverAllowed("s1") {
		t.Fatal("stopped server must be gated")
	}
	manager.SetServerDisabled("s1", false)
	if !manager.serverAllowed("s1") {
		t.Fatal("started server must be allowed again")
	}
}

// FR-A8: growth is capped at 60s and carries ±20% jitter.
func TestNextDelayJitterAndCap(t *testing.T) {
	for i := 0; i < 100; i++ {
		if d := nextDelay(time.Second); d < 1600*time.Millisecond || d > 2400*time.Millisecond {
			t.Fatalf("nextDelay(1s) = %v, want 1.6s..2.4s", d)
		}
		if d := nextDelay(45 * time.Second); d > maxRetryDelay || d < 48*time.Second {
			t.Fatalf("nextDelay(45s) = %v, want 48s..60s", d)
		}
	}
}
