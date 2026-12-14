package route

import (
	"context"
	"golang.org/x/crypto/ssh"
	"testing"
	"time"
)

func TestBorrowExactSSHGenerationFromMultiHop(t *testing.T) {
	last := newSSHTestServer(t, "b", nil)
	first := newSSHTestServer(t, "a", func(string, int) (string, error) { return last.addr, nil })
	session, watcher := newTestSession(t, "path", []HopConfig{serverHopConfig(t, "first", "first", first.addr, "a"), serverHopConfig(t, "last", "last", last.addr, "b")}, map[string]ssh.PublicKey{"first": first.hostKey, "last": last.hostKey}, nil)
	session.Start(context.Background())
	defer session.Stop()
	ready := watcher.waitState(t, StateReady, 5*time.Second)
	m := NewManager(nil)
	m.sessions["path"] = &sessionEntry{session: session, refs: 1}
	for i, id := range []string{"first", "last"} {
		client := m.ConnectedServerClient(id, ready.Hops[i].ConnectedAt)
		if client == nil || client != session.hops[i].client {
			t.Fatalf("wrong SSH client for %s", id)
		}
		if m.ConnectedServerClient(id, ready.Hops[i].ConnectedAt-1) != nil {
			t.Fatal("reused stale connection")
		}
	}
	if m.ConnectedServerClient("unknown", ready.Hops[0].ConnectedAt) != nil {
		t.Fatal("reused unrelated connection")
	}
}
