package domain

import (
	"errors"
	"fmt"
)

// ErrorKind classifies errors at the domain boundary. The tunnel layer makes
// retry decisions from these kinds, not from SSH library error strings.
type ErrorKind string

const (
	ErrAuth      ErrorKind = "auth"
	ErrHostKey   ErrorKind = "host_key"
	ErrNetwork   ErrorKind = "network"
	ErrPortInUse ErrorKind = "port_in_use"
	ErrConfig    ErrorKind = "config"
	ErrCancelled ErrorKind = "cancelled"
	ErrForward   ErrorKind = "forward"
)

type Error struct {
	Kind ErrorKind
	Op   string
	Err  error
}

func (e *Error) Error() string {
	if e.Op == "" {
		return fmt.Sprintf("%s: %v", e.Kind, e.Err)
	}
	return fmt.Sprintf("%s: %s: %v", e.Kind, e.Op, e.Err)
}

func (e *Error) Unwrap() error { return e.Err }

func NewError(kind ErrorKind, op string, err error) *Error {
	return &Error{Kind: kind, Op: op, Err: err}
}

func IsKind(err error, kind ErrorKind) bool {
	var domainErr *Error
	return errors.As(err, &domainErr) && domainErr.Kind == kind
}

// Fatal reports errors that must stop retrying and surface to the user.
func Fatal(err error) bool {
	if err == nil {
		return false
	}
	var domainErr *Error
	if errors.As(err, &domainErr) {
		switch domainErr.Kind {
		case ErrAuth, ErrHostKey, ErrPortInUse, ErrConfig:
			return true
		}
	}
	return false
}

type SSHTarget struct {
	Host string
	Port int
	User string
}

func (t SSHTarget) Address() string {
	return fmt.Sprintf("%s:%d", t.Host, t.Port)
}

type Auth struct {
	Password   string
	PrivateKey []byte
	Passphrase []byte
}

type Forward struct {
	LocalHost  string
	LocalPort  int
	RemoteHost string
	RemotePort int
}

func (f Forward) LocalAddress() string {
	host := f.LocalHost
	if host == "" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("%s:%d", host, f.LocalPort)
}

func (f Forward) RemoteAddress() string {
	return fmt.Sprintf("%s:%d", f.RemoteHost, f.RemotePort)
}
