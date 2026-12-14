// Package portablevault implements an optional portable secret-state
// envelope. The default application storage stays DPAPI-encrypted; this
// package is only used when the user explicitly enables portable mode.
package portablevault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

const (
	magic = "SSPORT1\n"
	// HeaderSize is the number of bytes needed to identify a portable envelope.
	HeaderSize  = len(magic)
	formatVer   = 1
	kdfName     = "argon2id"
	keyLen      = 32
	saltLen     = 16
	nonceLen    = 12
	recoveryLen = 32
)

var (
	ErrNotPortable     = errors.New("portable vault: not a portable envelope")
	ErrInvalidPassword = errors.New("portable vault: invalid password")
	ErrInvalidRecovery = errors.New("portable vault: invalid recovery key")
	ErrCorrupt         = errors.New("portable vault: corrupt envelope")
	ErrUnsupported     = errors.New("portable vault: unsupported format")
	ErrWeakParameters  = errors.New("portable vault: weak or excessive KDF parameters")
	ErrEmptyPassword   = errors.New("portable vault: password must not be empty")
)

// Params are the Argon2id cost parameters stored in the envelope. They are
// written to the file so a future version can still open older vaults.
type Params struct {
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memoryKiB"`
	Threads uint8  `json:"threads"`
}

// DefaultParams is the production cost profile. It is intentionally memory
// hard (64 MiB) but still usable on ordinary Windows laptops.
func DefaultParams() Params {
	return Params{Time: 3, Memory: 64 * 1024, Threads: 2}
}

type envelope struct {
	Version         int    `json:"version"`
	KDF             string `json:"kdf"`
	Time            uint32 `json:"time"`
	Memory          uint32 `json:"memoryKiB"`
	Threads         uint8  `json:"threads"`
	Salt            string `json:"salt"`
	WrapNonce       string `json:"wrapNonce"`
	WrappedDEK      string `json:"wrappedDek"`
	PayloadNonce    string `json:"payloadNonce"`
	Payload         string `json:"payload"`
	Recovery        bool   `json:"recovery"`
	RecoveryNonce   string `json:"recoveryNonce,omitempty"`
	RecoveryWrapped string `json:"recoveryWrappedDek,omitempty"`
}

// Session holds an unlocked data key so repeated commits can re-encrypt state
// without asking for the password again. It never exposes the DEK.
type Session struct {
	env envelope
	dek []byte
}

// Metadata is safe to inspect before unlocking.
type Metadata struct {
	Version           int
	KDF               string
	Params            Params
	RecoveryAvailable bool
}

// IsPortable reports whether data starts with the portable envelope magic.
func IsPortable(data []byte) bool {
	return strings.HasPrefix(string(data), magic)
}

// Seal encrypts plaintext under a random data key. The data key is wrapped
// both by the password-derived Argon2id key and by a fresh recovery key.
// The returned recovery key is shown to the user once and is not persisted in
// plaintext.
func Seal(plaintext []byte, password string, params Params) ([]byte, string, error) {
	return seal(plaintext, password, params, true)
}

// SealPassword uses only the password to wrap the data key.
func SealPassword(plaintext []byte, password string, params Params) ([]byte, error) {
	data, _, err := seal(plaintext, password, params, false)
	return data, err
}

func seal(plaintext []byte, password string, params Params, withRecovery bool) ([]byte, string, error) {
	if password == "" {
		return nil, "", ErrEmptyPassword
	}
	if err := validateParams(params); err != nil {
		return nil, "", err
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, "", fmt.Errorf("portable vault: salt: %w", err)
	}
	dek := make([]byte, keyLen)
	if _, err := rand.Read(dek); err != nil {
		return nil, "", fmt.Errorf("portable vault: data key: %w", err)
	}
	defer clear(dek)
	passwordKey := argon2.IDKey([]byte(password), salt, params.Time, params.Memory, params.Threads, keyLen)
	defer clear(passwordKey)
	wrappedDEK, wrapNonce, err := wrapKey(passwordKey, dek, passwordAAD(params, salt))
	if err != nil {
		return nil, "", err
	}
	payload, payloadNonce, err := sealPayload(dek, plaintext)
	if err != nil {
		return nil, "", err
	}

	env := envelope{
		Version:      formatVer,
		KDF:          kdfName,
		Time:         params.Time,
		Memory:       params.Memory,
		Threads:      params.Threads,
		Salt:         base64.StdEncoding.EncodeToString(salt),
		WrapNonce:    base64.StdEncoding.EncodeToString(wrapNonce),
		WrappedDEK:   base64.StdEncoding.EncodeToString(wrappedDEK),
		PayloadNonce: base64.StdEncoding.EncodeToString(payloadNonce),
		Payload:      base64.StdEncoding.EncodeToString(payload),
	}
	var recoveryText string
	if withRecovery {
		recovery := make([]byte, recoveryLen)
		defer clear(recovery)
		if _, err := rand.Read(recovery); err != nil {
			return nil, "", err
		}
		wrapped, nonce, err := wrapKey(recovery, dek, recoveryAAD())
		if err != nil {
			return nil, "", err
		}
		env.Recovery = true
		env.RecoveryWrapped = base64.StdEncoding.EncodeToString(wrapped)
		env.RecoveryNonce = base64.StdEncoding.EncodeToString(nonce)
		recoveryText = formatRecoveryKey(recovery)
	}
	body, err := json.Marshal(env)
	if err != nil {
		return nil, "", fmt.Errorf("portable vault: encode envelope: %w", err)
	}
	return append([]byte(magic), body...), recoveryText, nil
}

// Open decrypts a portable envelope with the user's password.
func Open(data []byte, password string) ([]byte, error) {
	session, plaintext, err := OpenSession(data, password)
	if session != nil {
		session.Close()
	}
	return plaintext, err
}

// OpenSession decrypts an envelope and keeps the data key in memory so the
// caller can re-encrypt changed state without another Argon2id derivation.
func OpenSession(data []byte, password string) (*Session, []byte, error) {
	env, err := parse(data)
	if err != nil {
		return nil, nil, err
	}
	if password == "" {
		return nil, nil, ErrEmptyPassword
	}
	salt, err := decodeField(env.Salt)
	if err != nil {
		return nil, nil, ErrCorrupt
	}
	key := argon2.IDKey([]byte(password), salt, env.Time, env.Memory, env.Threads, keyLen)
	defer clear(key)
	wrapped, err := decodeField(env.WrappedDEK)
	if err != nil {
		return nil, nil, ErrCorrupt
	}
	nonce, err := decodeField(env.WrapNonce)
	if err != nil || len(nonce) != nonceLen {
		return nil, nil, ErrCorrupt
	}
	dek, err := unwrapKey(key, wrapped, nonce, passwordAAD(Params{Time: env.Time, Memory: env.Memory, Threads: env.Threads}, salt))
	if err != nil {
		return nil, nil, ErrInvalidPassword
	}
	plaintext, err := openPayload(env, dek)
	if err != nil {
		clear(dek)
		return nil, nil, err
	}
	return &Session{env: env, dek: dek}, plaintext, nil
}

// Seal re-encrypts plaintext with the already-unlocked data key. It preserves
// the KDF parameters, wrapped key and recovery key, so the recovery key shown
// when the vault was created remains valid.
func (s *Session) Seal(plaintext []byte) ([]byte, error) {
	if s == nil || len(s.dek) != keyLen {
		return nil, ErrCorrupt
	}
	payload, nonce, err := sealPayload(s.dek, plaintext)
	if err != nil {
		return nil, err
	}
	env := s.env
	env.Payload = base64.StdEncoding.EncodeToString(payload)
	env.PayloadNonce = base64.StdEncoding.EncodeToString(nonce)
	body, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("portable vault: encode envelope: %w", err)
	}
	return append([]byte(magic), body...), nil
}

// Rewrap changes the password without re-encrypting the payload and without
// changing the recovery key. It returns the new file bytes and a new Session
// with the updated envelope. The original session is not mutated, so a failed
// disk write can leave the caller on the old password.
func (s *Session) Rewrap(password string) ([]byte, *Session, error) {
	return s.rewrap(password, false)
}

// UpgradeKDF strengthens the password wrapping on a freshly opened envelope.
// Pass the password used to open it. If its time and memory costs already meet
// the current policy, both results are nil and no new key is derived.
func (s *Session) UpgradeKDF(password string) ([]byte, *Session, error) {
	return s.rewrap(password, true)
}

func (s *Session) rewrap(password string, upgradeOnly bool) ([]byte, *Session, error) {
	if s == nil || len(s.dek) != keyLen {
		return nil, nil, ErrCorrupt
	}
	if password == "" {
		return nil, nil, ErrEmptyPassword
	}
	params := Params{Time: s.env.Time, Memory: s.env.Memory, Threads: s.env.Threads}
	if upgradeOnly {
		floor := DefaultParams()
		if params.Time >= floor.Time && params.Memory >= floor.Memory {
			return nil, nil, nil
		}
		params.Time = max(params.Time, floor.Time)
		params.Memory = max(params.Memory, floor.Memory)
		params.Threads = max(params.Threads, floor.Threads)
	}
	if err := validateParams(params); err != nil {
		return nil, nil, err
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, fmt.Errorf("portable vault: salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, params.Time, params.Memory, params.Threads, keyLen)
	defer clear(key)
	wrapped, nonce, err := wrapKey(key, s.dek, passwordAAD(params, salt))
	if err != nil {
		return nil, nil, err
	}
	env := s.env
	env.Time, env.Memory, env.Threads = params.Time, params.Memory, params.Threads
	env.Salt = base64.StdEncoding.EncodeToString(salt)
	env.WrapNonce = base64.StdEncoding.EncodeToString(nonce)
	env.WrappedDEK = base64.StdEncoding.EncodeToString(wrapped)
	body, err := json.Marshal(env)
	if err != nil {
		return nil, nil, fmt.Errorf("portable vault: encode envelope: %w", err)
	}
	dek := append([]byte(nil), s.dek...)
	return append([]byte(magic), body...), &Session{env: env, dek: dek}, nil
}

// Close wipes the in-memory data key.
func (s *Session) Close() {
	if s == nil {
		return
	}
	clear(s.dek)
	s.dek = nil
}

// OpenWithRecovery decrypts a portable envelope with the recovery key shown at
// Seal time. The password is not needed.
func OpenWithRecovery(data []byte, recoveryKey string) ([]byte, error) {
	env, err := parse(data)
	if err != nil {
		return nil, err
	}
	if !env.Recovery || env.RecoveryWrapped == "" || env.RecoveryNonce == "" {
		return nil, ErrInvalidRecovery
	}
	recovery, err := parseRecoveryKey(recoveryKey)
	if err != nil {
		return nil, ErrInvalidRecovery
	}
	wrapped, err := decodeField(env.RecoveryWrapped)
	if err != nil {
		return nil, ErrCorrupt
	}
	nonce, err := decodeField(env.RecoveryNonce)
	if err != nil || len(nonce) != nonceLen {
		return nil, ErrCorrupt
	}
	dek, err := unwrapKey(recovery, wrapped, nonce, recoveryAAD())
	if err != nil {
		return nil, ErrInvalidRecovery
	}
	return openPayload(env, dek)
}

// Metadata parses the unencrypted header without deriving a key.
func MetadataOf(data []byte) (Metadata, error) {
	env, err := parse(data)
	if err != nil {
		return Metadata{}, err
	}
	return Metadata{
		Version:           env.Version,
		KDF:               env.KDF,
		Params:            Params{Time: env.Time, Memory: env.Memory, Threads: env.Threads},
		RecoveryAvailable: env.Recovery && env.RecoveryWrapped != "" && env.RecoveryNonce != "",
	}, nil
}

func openPayload(env envelope, dek []byte) ([]byte, error) {
	payload, err := decodeField(env.Payload)
	if err != nil {
		return nil, ErrCorrupt
	}
	nonce, err := decodeField(env.PayloadNonce)
	if err != nil || len(nonce) != nonceLen {
		return nil, ErrCorrupt
	}
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, ErrCorrupt
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrCorrupt
	}
	plain, err := gcm.Open(nil, nonce, payload, payloadAAD())
	if err != nil {
		return nil, ErrCorrupt
	}
	return plain, nil
}

func parse(data []byte) (envelope, error) {
	if !IsPortable(data) {
		return envelope{}, ErrNotPortable
	}
	var env envelope
	if err := json.Unmarshal(data[len(magic):], &env); err != nil {
		return envelope{}, fmt.Errorf("%w: json", ErrCorrupt)
	}
	if env.Version != formatVer {
		return envelope{}, fmt.Errorf("%w: version %d", ErrUnsupported, env.Version)
	}
	if env.KDF != kdfName {
		return envelope{}, fmt.Errorf("%w: KDF %q", ErrUnsupported, env.KDF)
	}
	if err := validateParams(Params{Time: env.Time, Memory: env.Memory, Threads: env.Threads}); err != nil {
		return envelope{}, err
	}
	return env, nil
}

func validateParams(p Params) error {
	if p.Time < 1 || p.Time > 32 {
		return fmt.Errorf("%w: time=%d", ErrWeakParameters, p.Time)
	}
	if p.Memory < 1024 || p.Memory > 1024*1024 {
		return fmt.Errorf("%w: memory=%d", ErrWeakParameters, p.Memory)
	}
	if p.Threads < 1 || p.Threads > 16 {
		return fmt.Errorf("%w: threads=%d", ErrWeakParameters, p.Threads)
	}
	return nil
}

func passwordAAD(p Params, salt []byte) []byte {
	buf := make([]byte, 0, 64)
	buf = append(buf, "SSPORT1|password|"...)
	buf = append(buf, kdfName...)
	var n [4]byte
	for _, v := range []uint32{p.Time, p.Memory} {
		binary.BigEndian.PutUint32(n[:], v)
		buf = append(buf, n[:]...)
	}
	buf = append(buf, p.Threads)
	buf = append(buf, salt...)
	return buf
}

func recoveryAAD() []byte { return []byte("SSPORT1|recovery") }
func payloadAAD() []byte  { return []byte("SSPORT1|payload") }

func wrapKey(kek, dek, aad []byte) ([]byte, []byte, error) {
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, nil, fmt.Errorf("portable vault: wrap cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, fmt.Errorf("portable vault: wrap GCM: %w", err)
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("portable vault: wrap nonce: %w", err)
	}
	return gcm.Seal(nil, nonce, dek, aad), nonce, nil
}

func unwrapKey(kek, wrapped, nonce, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(kek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, wrapped, aad)
}

func sealPayload(dek, plaintext []byte) ([]byte, []byte, error) {
	block, err := aes.NewCipher(dek)
	if err != nil {
		return nil, nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, err
	}
	nonce := make([]byte, nonceLen)
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, payloadAAD()), nonce, nil
}

func decodeField(value string) ([]byte, error) {
	data, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return nil, err
	}
	return data, nil
}

var recoveryEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

func formatRecoveryKey(raw []byte) string {
	encoded := recoveryEncoding.EncodeToString(raw)
	parts := make([]string, 0, (len(encoded)+3)/4)
	for len(encoded) > 0 {
		n := 4
		if len(encoded) < n {
			n = len(encoded)
		}
		parts = append(parts, encoded[:n])
		encoded = encoded[n:]
	}
	return strings.Join(parts, "-")
}

func parseRecoveryKey(value string) ([]byte, error) {
	cleaned := strings.ToUpper(value)
	cleaned = strings.NewReplacer("-", "", " ", "", "\t", "", "\n", "", "\r", "").Replace(cleaned)
	raw, err := recoveryEncoding.DecodeString(cleaned)
	if err != nil || len(raw) != recoveryLen {
		return nil, ErrInvalidRecovery
	}
	return raw, nil
}

// ConstantTimeRecoveryEqual is exposed for tests that need a non-byte-wise
// comparison of recovery keys; it is not used in the unlock path.
func ConstantTimeRecoveryEqual(a, b string) bool {
	aa, errA := parseRecoveryKey(a)
	bb, errB := parseRecoveryKey(b)
	return errA == nil && errB == nil && subtle.ConstantTimeCompare(aa, bb) == 1
}
