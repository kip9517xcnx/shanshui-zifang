package sshauth

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
	"golang.org/x/crypto/ssh"
)

type memoryKnown struct {
	mu   sync.Mutex
	keys map[string][]byte
}

func newMemoryKnown() *memoryKnown {
	return &memoryKnown{keys: map[string][]byte{}}
}

func (m *memoryKnown) KnownHost(host string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	key, ok := m.keys[host]
	return key, ok
}

func (m *memoryKnown) SetKnownHost(host string, key []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.keys[host] = append([]byte(nil), key...)
	return nil
}

func (m *memoryKnown) DeleteKnownHost(host string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.keys, host)
	return nil
}

type fakeWaiter struct {
	confirmed chan string
	rejected  chan string
	onConfirm func(string)
}

func newFakeWaiter() *fakeWaiter {
	return &fakeWaiter{confirmed: make(chan string, 4), rejected: make(chan string, 4)}
}

func (w *fakeWaiter) HostKeyConfirmed(address string) {
	if w.onConfirm != nil {
		w.onConfirm(address)
	}
	w.confirmed <- address
}

func (w *fakeWaiter) HostKeyRejected(address, _ string) {
	w.rejected <- address
}

func testPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

func callbackError(t *testing.T, callback ssh.HostKeyCallback, key ssh.PublicKey) error {
	t.Helper()
	return callback("host", nil, key)
}

func TestFirstUseConfirmationFlow(t *testing.T) {
	known := newMemoryKnown()
	service := New(known)
	waiter := newFakeWaiter()
	key := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")

	err := callbackError(t, callback, key)
	if !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatalf("first callback = %v", err)
	}
	pending := service.Pending()
	if len(pending) != 1 || pending[0].Address != "ssh.example.com:22" ||
		pending[0].Fingerprint != ssh.FingerprintSHA256(key) ||
		len(pending[0].ServerIDs) != 1 || pending[0].ServerIDs[0] != "server-1" {
		t.Fatalf("pending = %+v", pending)
	}

	if err := service.Confirm("ssh.example.com:22", "wrong-fingerprint"); err == nil {
		t.Fatal("wrong fingerprint accepted")
	}
	if len(service.Pending()) != 1 {
		t.Fatal("wrong fingerprint cleared pending")
	}

	if err := service.Confirm("ssh.example.com:22", ssh.FingerprintSHA256(key)); err != nil {
		t.Fatal(err)
	}
	select {
	case address := <-waiter.confirmed:
		if address != "ssh.example.com:22" {
			t.Fatalf("confirmed address = %q", address)
		}
	case <-time.After(time.Second):
		t.Fatal("waiter was not confirmed")
	}
	if len(service.Pending()) != 0 {
		t.Fatal("pending was not cleared")
	}
	if err := callbackError(t, callback, key); err != nil {
		t.Fatalf("known key rejected: %v", err)
	}
	stored, ok := known.KnownHost("ssh.example.com:22")
	if !ok || string(stored) != string(key.Marshal()) {
		t.Fatal("known host was not persisted")
	}
}

func TestRejectFailsWaiters(t *testing.T) {
	service := New(newMemoryKnown())
	waiter := newFakeWaiter()
	key := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	if err := callbackError(t, callback, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatalf("callback = %v", err)
	}
	if err := service.Reject("ssh.example.com:22", "user declined"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waiter.rejected:
	case <-time.After(time.Second):
		t.Fatal("waiter was not rejected")
	}
	if len(service.Pending()) != 0 {
		t.Fatal("pending was not cleared")
	}
}

func TestChangedKeyWhilePendingIsRejected(t *testing.T) {
	service := New(newMemoryKnown())
	waiter := newFakeWaiter()
	first := testPublicKey(t)
	second := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	if err := callbackError(t, callback, first); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatalf("callback = %v", err)
	}
	err := callbackError(t, callback, second)
	if !errors.Is(err, sshclient.ErrHostKeyMismatch) {
		t.Fatalf("changed key error = %v", err)
	}
	pending := service.Pending()
	if len(pending) != 1 || pending[0].Fingerprint != ssh.FingerprintSHA256(first) {
		t.Fatalf("pending changed: %+v", pending)
	}
}

func TestKnownKeyMismatchIsRejected(t *testing.T) {
	known := newMemoryKnown()
	service := New(known)
	stored := testPublicKey(t)
	if err := known.SetKnownHost("ssh.example.com:22", stored.Marshal()); err != nil {
		t.Fatal(err)
	}
	waiter := newFakeWaiter()
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	err := callbackError(t, callback, testPublicKey(t))
	if !errors.Is(err, sshclient.ErrHostKeyMismatch) {
		t.Fatalf("mismatch error = %v", err)
	}
}

func TestMultipleWaitersShareOnePending(t *testing.T) {
	service := New(newMemoryKnown())
	first := newFakeWaiter()
	second := newFakeWaiter()
	key := testPublicKey(t)
	cb1 := service.Callback("session-1", first, "server-1", "ssh.example.com:22")
	cb2 := service.Callback("session-2", second, "server-2", "ssh.example.com:22")
	if err := callbackError(t, cb1, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatal(err)
	}
	if err := callbackError(t, cb2, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatal(err)
	}
	pending := service.Pending()
	if len(pending) != 1 || len(pending[0].ServerIDs) != 2 {
		t.Fatalf("pending = %+v", pending)
	}
	if err := service.Confirm("ssh.example.com:22", ssh.FingerprintSHA256(key)); err != nil {
		t.Fatal(err)
	}
	for _, waiter := range []*fakeWaiter{first, second} {
		select {
		case <-waiter.confirmed:
		case <-time.After(time.Second):
			t.Fatal("a waiter was not confirmed")
		}
	}
}

func TestConfirmNotifiesAfterUnlock(t *testing.T) {
	service := New(newMemoryKnown())
	waiter := newFakeWaiter()
	waiter.onConfirm = func(string) {
		// If Confirm held the service lock while notifying, this would deadlock.
		if got := service.Pending(); len(got) != 0 {
			t.Errorf("pending during notification = %+v", got)
		}
	}
	key := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	if err := callbackError(t, callback, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- service.Confirm("ssh.example.com:22", ssh.FingerprintSHA256(key)) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Confirm deadlocked while notifying")
	}
}

func TestResetKnownHostPromptsAgain(t *testing.T) {
	known := newMemoryKnown()
	service := New(known)
	waiter := newFakeWaiter()
	key := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	if err := callbackError(t, callback, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatal(err)
	}
	if err := service.Confirm("ssh.example.com:22", ssh.FingerprintSHA256(key)); err != nil {
		t.Fatal(err)
	}
	if err := service.ResetKnownHost("ssh.example.com:22"); err != nil {
		t.Fatal(err)
	}
	if _, ok := known.KnownHost("ssh.example.com:22"); ok {
		t.Fatal("known host was not removed")
	}
	if err := callbackError(t, callback, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatalf("after reset callback = %v", err)
	}
}

func TestPendingExpires(t *testing.T) {
	service := New(newMemoryKnown())
	current := time.Now()
	service.now = func() time.Time { return current }
	waiter := newFakeWaiter()
	key := testPublicKey(t)
	callback := service.Callback("session-1", waiter, "server-1", "ssh.example.com:22")
	if err := callbackError(t, callback, key); !errors.Is(err, sshclient.ErrHostKeyPending) {
		t.Fatal(err)
	}
	current = current.Add(11 * time.Minute)
	if pending := service.Pending(); len(pending) != 0 {
		t.Fatalf("expired pending = %+v", pending)
	}
	select {
	case <-waiter.rejected:
	case <-time.After(time.Second):
		t.Fatal("expired waiter was not rejected")
	}
}
