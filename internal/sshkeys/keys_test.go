package sshkeys

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"golang.org/x/crypto/ssh"
)

func TestEncryptedOpenSSHPublicWithoutSidecar(t *testing.T) {
	dir := t.TempDir()
	pass := []byte("fixture passphrase")
	generated, err := Generate(dir, "work-machine", pass, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	private, err := os.ReadFile(generated.Path)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(private)
	if _, err = ssh.ParsePrivateKey(private); err == nil {
		t.Fatal("protected key accepted without its passphrase")
	}
	signer, err := ssh.ParsePrivateKeyWithPassphrase(private, pass)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(generated.Path + ".pub"); err != nil {
		t.Fatal(err)
	}
	entry, err := Inspect(generated.Path)
	if err != nil {
		t.Fatal(err)
	}
	if !entry.HasPrivate || entry.Fingerprint != ssh.FingerprintSHA256(signer.PublicKey()) || entry.PublicKey != generated.PublicKey {
		t.Fatal("public header did not match the real signer")
	}
	raw, err := json.Marshal(entry)
	if err != nil || bytes.Contains(raw, pass) || bytes.Contains(raw, []byte("PRIVATE KEY")) {
		t.Fatal("unexpected secret in UI representation")
	}
}

func TestPublicOnlyAndMismatchedSidecar(t *testing.T) {
	dir := t.TempDir()
	a, err := Generate(dir, "first", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b, err := Generate(dir, "second", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	standalone := filepath.Join(dir, "public-only.pub")
	if err = os.WriteFile(standalone, []byte(b.PublicKey+" example\n"), 0644); err != nil {
		t.Fatal(err)
	}
	entry, err := Inspect(standalone)
	if err != nil || entry.HasPrivate || entry.File != standalone || entry.PublicKey != b.PublicKey+" example" {
		t.Fatalf("public-only classification: %v", err)
	}
	if err = os.WriteFile(a.Path+".pub", []byte(b.PublicKey), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(a.Path + ".pub"); err == nil {
		t.Fatal("mismatched public key accepted for login")
	}
	entry, err = Inspect(a.Path)
	if err != nil || entry.PublicKey != a.PublicKey {
		t.Fatal("sidecar replaced the embedded identity")
	}
	if err = os.WriteFile(strings.TrimSuffix(standalone, ".pub"), []byte("unrelated file"), 0644); err != nil {
		t.Fatal(err)
	}
	again, err := Lookup(strings.TrimSuffix(standalone, ".pub"))
	if err != nil || again.HasPrivate || again.PublicKey != b.PublicKey+" example" {
		t.Fatal("explicit public-only registration did not survive reopening")
	}
	if err = os.WriteFile(standalone, []byte("not an SSH key"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(standalone); err == nil {
		t.Fatal("invalid public key accepted")
	}
}

func TestGenerateExclusivePair(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "existing")
	if err := os.WriteFile(path+".pub", []byte("preserve"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Generate(dir, "existing", nil, t.TempDir()); err == nil {
		t.Fatal("overwrote an existing public file")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("orphaned private file")
	}
	data, err := os.ReadFile(path + ".pub")
	if err != nil || string(data) != "preserve" {
		t.Fatal("existing file changed")
	}
	for _, name := range []string{"../outside", ".", "", "wrong.pub", "a:b"} {
		if _, err := Generate(dir, name, nil, t.TempDir()); err == nil {
			t.Fatalf("invalid filename accepted: %s", name)
		}
	}
	var wg sync.WaitGroup
	success := make(chan Entry, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if e, err := Generate(dir, "race", nil, t.TempDir()); err == nil {
				success <- e
			}
		}()
	}
	wg.Wait()
	close(success)
	if len(success) != 1 {
		t.Fatal("expected one complete pair")
	}
	e := <-success
	r, err := Inspect(e.Path + ".pub")
	if err != nil || r.PublicKey != e.PublicKey {
		t.Fatal("inconsistent generated pair")
	}
}

func TestScanUserTreeDeduplicatesAndCancels(t *testing.T) {
	root := t.TempDir()
	sshDir := filepath.Join(root, ".ssh")
	nested := filepath.Join(root, "docs", "nested")
	for _, d := range []string{sshDir, nested} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []string{root, sshDir, nested, t.TempDir()} {
		if _, err := Generate(d, "work", nil, t.TempDir()); err != nil {
			t.Fatal(err)
		}
	}
	var paths []string
	err := Scan(context.Background(), root, func(e Entry) error { paths = append(paths, e.Path); return nil })
	if err != nil || len(paths) != 3 {
		t.Fatalf("got %d keys: %v", len(paths), err)
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, root+string(filepath.Separator)) {
			t.Fatal("left the selected root")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	count := 0
	err = Scan(ctx, root, func(Entry) error { count++; cancel(); return nil })
	if !errors.Is(err, context.Canceled) || count != 1 {
		t.Fatal("scan kept running after cancellation")
	}
}

func TestScanFindsCustomFilenameFromItsHeader(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "project")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	key, err := Generate(dir, "bastion.production", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(key.Path + ".pub"); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a key"), 0600); err != nil {
		t.Fatal(err)
	}
	var found []Entry
	err = Scan(context.Background(), root, func(e Entry) error { found = append(found, e); return nil })
	if err != nil || len(found) != 1 || found[0].Fingerprint != key.Fingerprint {
		t.Fatal("failed to recognize a standalone SSH key under a custom name")
	}
}
