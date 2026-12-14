package wallet

import (
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/crypto"
	bip39 "github.com/fbsobreira/go-bip39"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
	"github.com/fbsobreira/gotron-sdk/pkg/keys/hd"
	"github.com/fbsobreira/gotron-sdk/pkg/mnemonic"
	"golang.org/x/text/unicode/norm"
)

type secret struct{ Words, Extension []byte }

func Generate() (string, error) { return mnemonic.Generate(128) }
func importSecret(phrase, extension string) (secret, error) {
	words := strings.Join(strings.Fields(phrase), " ")
	if mnemonic.Validate(words) != nil {
		return secret{}, errors.New("英文 BIP39 助记词的单词或校验和不正确")
	}
	return secret{[]byte(words), []byte(norm.NFKD.String(extension))}, nil
}
func (s secret) seed() []byte { return bip39.NewSeed(string(s.Words), string(s.Extension)) }
func (s secret) id() string {
	seed := s.seed()
	defer clear(seed)
	digest := sha256.New()
	digest.Write([]byte("shanshui-wallet-id-v1"))
	digest.Write(seed)
	return hex.EncodeToString(digest.Sum(nil)[:16])
}
func (s secret) key(tron bool, index uint32) (*ecdsa.PrivateKey, error) {
	seed := s.seed()
	defer clear(seed)
	return deriveKey(seed, tron, index)
}
func deriveKey(seed []byte, tron bool, index uint32) (*ecdsa.PrivateKey, error) {
	coin := 60
	if tron {
		coin = 195
	}
	path := fmt.Sprintf("44'/%d'/0'/0/%d", coin, index)
	master, chain := hd.ComputeMastersFromSeed(seed, []byte("Bitcoin seed"))
	defer clear(master[:])
	defer clear(chain[:])
	raw, err := hd.DerivePrivateKeyForPath(crypto.S256(), master, chain, path)
	if err != nil {
		return nil, err
	}
	defer clear(raw[:])
	return crypto.ToECDSA(raw[:])
}
func wipeKey(k *ecdsa.PrivateKey) { clear(k.D.Bits()); k.D.SetInt64(0) }

type Addresses struct{ EVM, TRON string }

func (s secret) addresses() (Addresses, error) {
	e, err := s.key(false, 0)
	if err != nil {
		return Addresses{}, err
	}
	defer wipeKey(e)
	t, err := s.key(true, 0)
	if err != nil {
		return Addresses{}, err
	}
	defer wipeKey(t)
	return Addresses{crypto.PubkeyToAddress(e.PublicKey).Hex(), address.PubkeyToAddress(t.PublicKey).String()}, nil
}
func (a Addresses) forNetwork(n Network) string {
	if n.Tron {
		return a.TRON
	}
	return a.EVM
}
