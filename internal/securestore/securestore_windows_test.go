package securestore

import (
	"bytes"
	"testing"
)

func TestProtectUnprotectRoundTrip(t *testing.T) {
	plain := []byte(`{"password":"super-secret-value","user":"ops"}`)
	encrypted, err := Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encrypted, []byte("super-secret-value")) {
		t.Fatal("ciphertext contains plaintext secret")
	}
	decrypted, err := Unprotect(encrypted)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decrypted, plain) {
		t.Fatalf("round trip mismatch: %q", decrypted)
	}
}
