package portablevault

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func testParams() Params { return Params{Time: 1, Memory: 8 * 1024, Threads: 1} }

func TestSealOpenAndRecovery(t *testing.T) {
	plaintext := []byte(`{"profiles":[{"id":"t1"}],"credentials":[{"password":"secret"}]}`)
	data, recovery, err := Seal(plaintext, "correct horse battery staple", testParams())
	if err != nil {
		t.Fatal(err)
	}
	if !IsPortable(data) {
		t.Fatal("sealed data is not marked portable")
	}
	if !strings.Contains(recovery, "-") {
		t.Fatalf("recovery key is not grouped: %q", recovery)
	}
	meta, err := MetadataOf(data)
	if err != nil {
		t.Fatal(err)
	}
	if !meta.RecoveryAvailable || meta.KDF != kdfName || meta.Params != testParams() {
		t.Fatalf("metadata = %+v", meta)
	}
	got, err := Open(data, "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatalf("plaintext mismatch")
	}
	recovered, err := OpenWithRecovery(data, recovery)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatalf("recovery plaintext mismatch")
	}
	if _, err := OpenWithRecovery(data, "AAAA-BBBB-CCCC-DDDD"); err == nil {
		t.Fatal("wrong recovery key accepted")
	}
}

func TestSessionResealPreservesRecovery(t *testing.T) {
	first := []byte("first state")
	data, recovery, err := Seal(first, "password", testParams())
	if err != nil {
		t.Fatal(err)
	}
	session, opened, err := OpenSession(data, "password")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(opened, first) {
		t.Fatal("initial plaintext mismatch")
	}
	second := []byte("second state")
	resealed, err := session.Seal(second)
	if err != nil {
		t.Fatal(err)
	}
	session.Close()
	got, err := Open(resealed, "password")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, second) {
		t.Fatal("resealed plaintext mismatch")
	}
	recovered, err := OpenWithRecovery(resealed, recovery)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(recovered, second) {
		t.Fatal("recovery after reseal mismatch")
	}
}

func TestRewrapKeepsRecoveryAndPayload(t *testing.T) {
	plaintext := []byte("stable state")
	data, recovery, err := Seal(plaintext, "old-password", testParams())
	if err != nil {
		t.Fatal(err)
	}
	session, _, err := OpenSession(data, "old-password")
	if err != nil {
		t.Fatal(err)
	}
	rewrapped, next, err := session.Rewrap("new-password")
	if err != nil {
		t.Fatal(err)
	}
	if next == nil {
		t.Fatal("missing new session")
	}
	if _, err := Open(rewrapped, "old-password"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("old password still works: %v", err)
	}
	got, err := Open(rewrapped, "new-password")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, plaintext) {
		t.Fatal("payload changed during rewrap")
	}
	recovered, err := OpenWithRecovery(rewrapped, recovery)
	if err != nil {
		t.Fatalf("recovery key stopped working: %v", err)
	}
	if !bytes.Equal(recovered, plaintext) {
		t.Fatal("recovery payload mismatch")
	}
	// The original session still has the old password envelope; a failed disk
	// write can keep using it.
	stillOld, err := session.Seal([]byte("still old"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(stillOld, "old-password"); err != nil {
		t.Fatalf("old session invalid after rewrap: %v", err)
	}
	next.Close()
	session.Close()
}

func TestWrongPasswordAndTamper(t *testing.T) {
	data, recovery, err := Seal([]byte("hello"), "password-1", testParams())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(data, "password-2"); !errors.Is(err, ErrInvalidPassword) {
		t.Fatalf("wrong password error = %v", err)
	}
	if _, err := Open([]byte("not a vault"), "password-1"); !errors.Is(err, ErrNotPortable) {
		t.Fatalf("non-vault error = %v", err)
	}
	// Flip a character inside the base64 payload; JSON remains valid but GCM
	// authentication must fail.
	idx := bytes.Index(data, []byte(`"payload":"`))
	if idx < 0 {
		t.Fatal("payload field not found")
	}
	tampered := append([]byte(nil), data...)
	pos := idx + len(`"payload":"`)
	if tampered[pos] == 'A' {
		tampered[pos] = 'B'
	} else {
		tampered[pos] = 'A'
	}
	if _, err := Open(tampered, "password-1"); err == nil {
		t.Fatal("tampered payload accepted")
	}
	if _, err := OpenWithRecovery(tampered, recovery); err == nil {
		t.Fatal("tampered payload accepted through recovery")
	}
	weak := testParams()
	weak.Memory = 512
	if _, _, err := Seal([]byte("x"), "password", weak); !errors.Is(err, ErrWeakParameters) {
		t.Fatalf("weak params error = %v", err)
	}
	if _, _, err := Seal([]byte("x"), "", testParams()); !errors.Is(err, ErrEmptyPassword) {
		t.Fatalf("empty password error = %v", err)
	}
}

func TestRecoveryKeyFormat(t *testing.T) {
	raw := make([]byte, 32)
	for i := range raw {
		raw[i] = byte(i)
	}
	key := formatRecoveryKey(raw)
	if len(key) == 0 || strings.Contains(key, "=") {
		t.Fatalf("bad recovery key format: %q", key)
	}
	parsed, err := parseRecoveryKey(strings.ToLower(strings.ReplaceAll(key, "-", " ")))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(parsed, raw) {
		t.Fatal("recovery key round trip mismatch")
	}
	if !ConstantTimeRecoveryEqual(key, strings.ToLower(key)) {
		t.Fatal("case-insensitive recovery compare failed")
	}
}

func TestUpgradeKDF(t *testing.T) {
	floor := DefaultParams()
	for _, tc := range []struct {
		name      string
		old, want Params
	}{
		{"older", testParams(), floor},
		{"mixed", Params{floor.Time + 1, floor.Memory / 2, floor.Threads + 1}, Params{floor.Time + 1, floor.Memory, floor.Threads + 1}},
		{"current", floor, floor},
		{"more memory", Params{floor.Time, floor.Memory + 1024, 1}, Params{floor.Time, floor.Memory + 1024, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const password = "test-only"
			plain := []byte("wallet envelope")
			original, recovery, err := Seal(plain, password, tc.old)
			if err != nil {
				t.Fatal(err)
			}
			s, _, err := OpenSession(original, password)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			updated, next, err := s.UpgradeKDF(password)
			if err != nil {
				t.Fatal(err)
			}
			defer next.Close()
			if tc.old == tc.want {
				if updated != nil || next != nil {
					t.Fatal("rewrote an adequate envelope")
				}
				return
			}
			meta, err := MetadataOf(updated)
			if err != nil || meta.Params != tc.want {
				t.Fatalf("parameters: %+v, %v", meta.Params, err)
			}
			if s.env.Payload != next.env.Payload || s.env.PayloadNonce != next.env.PayloadNonce || s.env.Salt == next.env.Salt || s.env.WrappedDEK == next.env.WrappedDEK {
				t.Fatal("expected a new password wrapper around the original encrypted payload")
			}
			if opened, err := Open(updated, password); err != nil || !bytes.Equal(opened, plain) {
				t.Fatal("password no longer opens payload", err)
			}
			if opened, err := OpenWithRecovery(updated, recovery); err != nil || !bytes.Equal(opened, plain) {
				t.Fatal("recovery no longer opens payload", err)
			}
		})
	}
}
