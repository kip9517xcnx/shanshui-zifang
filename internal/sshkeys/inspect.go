// Package sshkeys discovers public SSH identities and creates local OpenSSH key pairs.
package sshkeys

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Path identifies a pair even when only its .pub file is present. File is the
// actual member shown in the UI. Only HasPrivate entries may be used for SSH.
type Entry struct {
	Path        string `json:"path"`
	File        string `json:"file"`
	Algorithm   string `json:"algorithm,omitempty"`
	PublicKey   string `json:"publicKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	HasPrivate  bool   `json:"hasPrivate"`
}

const maxPublicBytes = 64 << 10

var errNotKey = errors.New("不是支持的 SSH 密钥文件")

func PathID(path string) string {
	if path == "" {
		return ""
	}
	if absolute, err := filepath.Abs(path); err == nil {
		path = absolute
	}
	path = filepath.Clean(path)
	if runtime.GOOS == "windows" {
		return strings.ToLower(path)
	}
	return path
}

func Inspect(path string) (Entry, error) {
	if !filepath.IsAbs(path) {
		return Entry{}, errors.New("请选择密钥文件的完整路径")
	}
	path = filepath.Clean(path)
	selectedPublic := strings.EqualFold(filepath.Ext(path), ".pub")
	base := path
	if selectedPublic {
		base = strings.TrimSuffix(path, filepath.Ext(path))
	}
	e := Entry{Path: base, File: base}
	publicFile := base + ".pub"
	if selectedPublic {
		publicFile = path
	}
	kind, embedded, privErr := privateIdentity(base)
	if privErr != nil && !selectedPublic && !os.IsNotExist(privErr) {
		return Entry{}, privErr
	}
	pub, comment, pubErr := publicIdentity(publicFile)
	if selectedPublic && pubErr != nil {
		return Entry{}, pubErr
	}
	if privErr == nil {
		e.HasPrivate = true
		e.Algorithm = kind
		if embedded != nil {
			if pub != nil && !bytes.Equal(embedded.Marshal(), pub.Marshal()) {
				if selectedPublic {
					return Entry{}, errors.New("公钥与同名私钥不匹配")
				}
				comment = ""
			}
			pub = embedded
		}
	} else if pub != nil {
		e.File = publicFile
	} else {
		return Entry{}, privErr
	}
	if pub != nil {
		e.Algorithm = pub.Type()
		e.Fingerprint = ssh.FingerprintSHA256(pub)
		e.PublicKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub)))
		if comment != "" {
			e.PublicKey += " " + comment
		}
	}
	return e, nil
}

// Lookup reopens a catalog pair by its stable base, including a standalone
// .pub next to an unrelated file of the same name.
func Lookup(path string) (Entry, error) {
	entry, err := Inspect(path)
	if err != nil && !os.IsNotExist(err) {
		if public, pubErr := Inspect(path + ".pub"); pubErr == nil {
			return public, nil
		}
	}
	return entry, err
}

func openRegular(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !availableLocally(info) {
		return nil, errNotKey
	}
	return os.Open(path)
}

func publicIdentity(path string) (ssh.PublicKey, string, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPublicBytes+1))
	if err != nil {
		return nil, "", err
	}
	line := bytes.TrimSpace(data)
	if len(data) > maxPublicBytes || bytes.ContainsAny(line, "\r\n") {
		return nil, "", errNotKey
	}
	key, comment, options, _, err := ssh.ParseAuthorizedKey(line)
	if err != nil || len(options) != 0 {
		return nil, "", errNotKey
	}
	if _, cert := key.(*ssh.Certificate); cert {
		return nil, "", errNotKey
	}
	return key, comment, nil
}

func privateIdentity(path string) (string, ssh.PublicKey, error) {
	f, err := openRegular(path)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 256)
	const begin = "-----BEGIN "
	prefix, err := r.Peek(len(begin))
	if err != nil || string(prefix) != begin {
		return "", nil, errNotKey
	}
	header, err := r.ReadSlice('\n')
	if err != nil {
		return "", nil, errNotKey
	}
	switch string(bytes.TrimSpace(header)) {
	case "-----BEGIN RSA PRIVATE KEY-----":
		return "RSA", nil, nil
	case "-----BEGIN EC PRIVATE KEY-----":
		return "ECDSA", nil, nil
	case "-----BEGIN DSA PRIVATE KEY-----":
		return "DSA", nil, nil
	case "-----BEGIN PRIVATE KEY-----":
		return "PKCS#8", nil, nil
	case "-----BEGIN OPENSSH PRIVATE KEY-----":
		key, err := openSSHPublic(base64.NewDecoder(base64.StdEncoding, r))
		return "OpenSSH", key, err
	default:
		return "", nil, errNotKey
	}
}

// PROTOCOL.key stores the public blob before the encrypted/private payload.
// Read only the envelope fields needed to identify the key, without a passphrase.
func openSSHPublic(r io.Reader) (ssh.PublicKey, error) {
	const magic = "openssh-key-v1\x00"
	var prefix [len(magic)]byte
	if _, err := io.ReadFull(r, prefix[:]); err != nil || string(prefix[:]) != magic {
		return nil, errNotKey
	}
	var n uint32
	for range 3 { // cipher name, KDF name and KDF options
		if binary.Read(r, binary.BigEndian, &n) != nil || n > maxPublicBytes {
			return nil, errNotKey
		}
		if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
			return nil, errNotKey
		}
	}
	if binary.Read(r, binary.BigEndian, &n) != nil || n != 1 {
		return nil, errNotKey
	}
	if binary.Read(r, binary.BigEndian, &n) != nil || n == 0 || n > maxPublicBytes {
		return nil, errNotKey
	}
	blob := make([]byte, n)
	if _, err := io.ReadFull(r, blob); err != nil {
		return nil, errNotKey
	}
	key, err := ssh.ParsePublicKey(blob)
	if err != nil {
		return nil, errNotKey
	}
	return key, nil
}
