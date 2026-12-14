package route

import (
	"errors"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
)

func TestServerDraftUsesUnsavedAddressAndKeepsSnapshot(t *testing.T) {
	server := newSSHTestServer(t, "test-fixture", nil)
	known := newTestKnownStore()
	auth := sshauth.New(known)
	manager := NewManager(auth)
	draft := serverHopConfig(t, "server", "SSH draft", server.addr, "test-fixture").Server
	saved := draft
	saved.Port = 1
	manager.SetSnapshot(NewSnapshot([]Server{saved}, nil, nil, nil, nil))

	steps, err := manager.TestServerDraft(draft)
	if len(steps) != 1 || steps[0].Address != server.addr || !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatalf("first draft probe = %+v, %v", steps, err)
	}
	pending := auth.Pending()
	if len(pending) != 1 {
		t.Fatalf("pending keys = %v", pending)
	}
	if err := auth.Confirm(pending[0].Address, pending[0].Fingerprint); err != nil {
		t.Fatal(err)
	}
	steps, err = manager.TestServerDraft(draft)
	if err != nil || len(steps) != 1 || !steps[0].OK {
		t.Fatalf("confirmed draft probe = %+v, %v", steps, err)
	}
	if got, _ := manager.snapshot.Server(saved.ID); got.Port != saved.Port || len(manager.Statuses()) != 0 {
		t.Fatal("draft probe changed a saved server or started a persistent session")
	}
}
