package sshclient

import (
	"errors"
	"fmt"
)

// Host-key callback outcomes are typed so the route session can distinguish a
// first-use prompt from a real rejection or a changed key. sshclient.Connect
// wraps callback errors in domain.ErrHostKey with %w, so errors.Is still finds
// these sentinels.
var (
	ErrHostKeyPending  = errors.New("host key pending")
	ErrHostKeyRejected = errors.New("host key rejected")
	ErrHostKeyMismatch = errors.New("host key mismatch")
)

type HostKeyPendingError struct {
	ServerID    string
	Address     string
	Fingerprint string
}

func (e *HostKeyPendingError) Error() string {
	return fmt.Sprintf("host key for %s requires confirmation (%s)", e.Address, e.Fingerprint)
}

func (e *HostKeyPendingError) Unwrap() error { return ErrHostKeyPending }

type HostKeyRejectedError struct {
	Address string
	Reason  string
}

func (e *HostKeyRejectedError) Error() string {
	if e.Reason == "" {
		return "host key rejected for " + e.Address
	}
	return "host key rejected for " + e.Address + ": " + e.Reason
}

func (e *HostKeyRejectedError) Unwrap() error { return ErrHostKeyRejected }

type HostKeyMismatchError struct {
	Address   string
	Stored    string
	Presented string
	Pending   bool
}

func (e *HostKeyMismatchError) Error() string {
	if e.Pending {
		return fmt.Sprintf("host key changed while waiting for confirmation for %s (pending %s, presented %s)", e.Address, e.Stored, e.Presented)
	}
	return fmt.Sprintf("host key mismatch for %s (stored %s, presented %s)", e.Address, e.Stored, e.Presented)
}

func (e *HostKeyMismatchError) Unwrap() error { return ErrHostKeyMismatch }
