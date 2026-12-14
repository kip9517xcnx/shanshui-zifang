package sshauth

import (
	"bytes"
	"crypto/subtle"
	"fmt"
	"net"
	"sort"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/domain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshclient"
	"golang.org/x/crypto/ssh"
)

const pendingTTL = 10 * time.Minute

// KnownHostStore is the small persistence surface sshauth needs. profile.Store
// implements it.
type KnownHostStore interface {
	KnownHost(host string) ([]byte, bool)
	SetKnownHost(host string, key []byte) error
	DeleteKnownHost(host string) error
}

// Waiter receives the outcome of a pending host-key confirmation. Sessions
// implement it; the service never holds its lock while calling a waiter.
type Waiter interface {
	HostKeyConfirmed(address string)
	HostKeyRejected(address string, reason string)
}

type PendingView struct {
	Address     string   `json:"address"`
	Fingerprint string   `json:"fingerprint"`
	ServerIDs   []string `json:"serverIds,omitempty"`
	CreatedAt   int64    `json:"createdAt"`
}

type pendingEntry struct {
	key         ssh.PublicKey
	fingerprint string
	serverIDs   map[string]struct{}
	createdAt   time.Time
}

type Service struct {
	mu      sync.Mutex
	known   KnownHostStore
	pending map[string]*pendingEntry
	waiters map[string]map[string]Waiter // address -> waiterID -> waiter
	now     func() time.Time
}

func New(known KnownHostStore) *Service {
	return &Service{
		known:   known,
		pending: map[string]*pendingEntry{},
		waiters: map[string]map[string]Waiter{},
		now:     time.Now,
	}
}

// Callback returns an ssh.HostKeyCallback for one server/session. waiterID
// must be stable and unique per session; the session key is a good choice.
func (s *Service) Callback(waiterID string, waiter Waiter, serverID, address string) ssh.HostKeyCallback {
	return func(_ string, _ net.Addr, key ssh.PublicKey) error {
		return s.check(waiterID, waiter, serverID, address, key)
	}
}

func (s *Service) check(waiterID string, waiter Waiter, serverID, address string, key ssh.PublicKey) error {
	if address == "" {
		return domain.NewError(domain.ErrConfig, "host key address", fmt.Errorf("empty address"))
	}
	if s.known != nil {
		if raw, ok := s.known.KnownHost(address); ok {
			stored, err := ssh.ParsePublicKey(raw)
			if err != nil {
				return domain.NewError(domain.ErrHostKey, "parse known host", err)
			}
			if bytes.Equal(stored.Marshal(), key.Marshal()) {
				return nil
			}
			return &sshclient.HostKeyMismatchError{
				Address: address, Stored: ssh.FingerprintSHA256(stored), Presented: ssh.FingerprintSHA256(key),
			}
		}
	}

	fingerprint := ssh.FingerprintSHA256(key)
	s.mu.Lock()
	expired := s.expireLocked()
	pending, exists := s.pending[address]
	if exists {
		if !bytes.Equal(pending.key.Marshal(), key.Marshal()) {
			s.mu.Unlock()
			s.notifyExpired(expired)
			return &sshclient.HostKeyMismatchError{
				Address: address, Stored: pending.fingerprint, Presented: fingerprint, Pending: true,
			}
		}
		pending.serverIDs[serverID] = struct{}{}
		s.addWaiterLocked(address, waiterID, waiter)
		s.mu.Unlock()
		s.notifyExpired(expired)
		return &sshclient.HostKeyPendingError{ServerID: serverID, Address: address, Fingerprint: pending.fingerprint}
	}

	s.pending[address] = &pendingEntry{
		key: key, fingerprint: fingerprint,
		serverIDs: map[string]struct{}{serverID: {}},
		createdAt: s.now(),
	}
	s.addWaiterLocked(address, waiterID, waiter)
	s.mu.Unlock()
	s.notifyExpired(expired)
	return &sshclient.HostKeyPendingError{ServerID: serverID, Address: address, Fingerprint: fingerprint}
}

func (s *Service) addWaiterLocked(address, waiterID string, waiter Waiter) {
	if waiter == nil || waiterID == "" {
		return
	}
	if s.waiters[address] == nil {
		s.waiters[address] = map[string]Waiter{}
	}
	s.waiters[address][waiterID] = waiter
}

// Confirm verifies the submitted fingerprint against the pending key, writes
// known_hosts, and then notifies every waiting session.
func (s *Service) Confirm(address, fingerprint string) error {
	if address == "" {
		return fmt.Errorf("address is required")
	}
	s.mu.Lock()
	expired := s.expireLocked()
	pending, ok := s.pending[address]
	if !ok {
		s.mu.Unlock()
		s.notifyExpired(expired)
		return fmt.Errorf("没有待确认的主机密钥")
	}
	actual := ssh.FingerprintSHA256(pending.key)
	if subtle.ConstantTimeCompare([]byte(actual), []byte(fingerprint)) != 1 {
		s.mu.Unlock()
		s.notifyExpired(expired)
		return fmt.Errorf("指纹不匹配，已拒绝保存")
	}
	if s.known != nil {
		if err := s.known.SetKnownHost(address, pending.key.Marshal()); err != nil {
			s.mu.Unlock()
			s.notifyExpired(expired)
			return fmt.Errorf("保存 known_hosts 失败：%w", err)
		}
	}
	waiters := s.takeWaitersLocked(address)
	delete(s.pending, address)
	s.mu.Unlock()
	s.notifyExpired(expired)
	for _, waiter := range waiters {
		waiter.HostKeyConfirmed(address)
	}
	return nil
}

func (s *Service) Reject(address, reason string) error {
	if address == "" {
		return fmt.Errorf("address is required")
	}
	s.mu.Lock()
	expired := s.expireLocked()
	if _, ok := s.pending[address]; !ok {
		s.mu.Unlock()
		s.notifyExpired(expired)
		return fmt.Errorf("没有待确认的主机密钥")
	}
	waiters := s.takeWaitersLocked(address)
	delete(s.pending, address)
	s.mu.Unlock()
	s.notifyExpired(expired)
	for _, waiter := range waiters {
		waiter.HostKeyRejected(address, reason)
	}
	return nil
}

// ResetKnownHost forgets a stored key so the next connection prompts again.
func (s *Service) ResetKnownHost(address string) error {
	if address == "" {
		return fmt.Errorf("address is required")
	}
	if s.known != nil {
		if err := s.known.DeleteKnownHost(address); err != nil {
			return err
		}
	}
	s.mu.Lock()
	expired := s.expireLocked()
	waiters := s.takeWaitersLocked(address)
	delete(s.pending, address)
	s.mu.Unlock()
	s.notifyExpired(expired)
	for _, waiter := range waiters {
		waiter.HostKeyRejected(address, "known host reset")
	}
	return nil
}

func (s *Service) Pending() []PendingView {
	s.mu.Lock()
	expired := s.expireLocked()
	out := make([]PendingView, 0, len(s.pending))
	for address, pending := range s.pending {
		serverIDs := make([]string, 0, len(pending.serverIDs))
		for id := range pending.serverIDs {
			serverIDs = append(serverIDs, id)
		}
		sort.Strings(serverIDs)
		out = append(out, PendingView{
			Address: address, Fingerprint: pending.fingerprint,
			ServerIDs: serverIDs, CreatedAt: pending.createdAt.UnixMilli(),
		})
	}
	s.mu.Unlock()
	s.notifyExpired(expired)
	sort.Slice(out, func(i, j int) bool { return out[i].Address < out[j].Address })
	return out
}

func (s *Service) takeWaitersLocked(address string) []Waiter {
	byID := s.waiters[address]
	delete(s.waiters, address)
	out := make([]Waiter, 0, len(byID))
	for _, waiter := range byID {
		out = append(out, waiter)
	}
	return out
}

type expiredWaiters struct {
	address string
	waiters []Waiter
}

func (s *Service) expireLocked() []expiredWaiters {
	if len(s.pending) == 0 {
		return nil
	}
	now := s.now()
	var out []expiredWaiters
	for address, pending := range s.pending {
		if now.Sub(pending.createdAt) < pendingTTL {
			continue
		}
		out = append(out, expiredWaiters{address: address, waiters: s.takeWaitersLocked(address)})
		delete(s.pending, address)
	}
	return out
}

func (s *Service) notifyExpired(expired []expiredWaiters) {
	for _, item := range expired {
		for _, waiter := range item.waiters {
			waiter.HostKeyRejected(item.address, "host key confirmation timed out")
		}
	}
}
