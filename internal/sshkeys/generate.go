package sshkeys

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"golang.org/x/crypto/ssh"
)

// Publish the private identity first. Its OpenSSH envelope contains the public key,
// so even an interruption before the optional sidecar leaves a usable identity.
func Generate(directory, name string, passphrase []byte, ledger string) (Entry, error) {
	name = strings.TrimSpace(name)
	if !filepath.IsAbs(directory) || !filepath.IsLocal(name) || name != filepath.Base(name) || strings.ContainsAny(name, "<>:\"/\\|?*\r\n") || strings.HasSuffix(name, ".") || strings.EqualFold(filepath.Ext(name), ".pub") {
		return Entry{}, errors.New("请选择保存目录并输入有效的私钥文件名")
	}
	path := filepath.Join(directory, name)
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return Entry{}, err
	}
	defer clear(private)
	var block *pem.Block
	if len(passphrase) == 0 {
		block, err = ssh.MarshalPrivateKey(private, "")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(private, "", passphrase)
	}
	if err != nil {
		return Entry{}, err
	}
	defer clear(block.Bytes)
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		return Entry{}, err
	}
	pub := ssh.MarshalAuthorizedKey(key)
	if _, err := os.Lstat(path + ".pub"); err == nil {
		return Entry{}, creationError(os.ErrExist)
	} else if !os.IsNotExist(err) {
		return Entry{}, err
	}
	privatePEM := pem.EncodeToMemory(block)
	defer clear(privatePEM)
	if err := atomicfile.CreateSecret(path, privatePEM, ledger); err != nil {
		return Entry{}, creationError(err)
	}
	if err := atomicfile.Create(path+".pub", pub); err != nil {
		return Entry{}, fmt.Errorf("私钥已保存到 %s，公钥文件未创建；可从本机密钥列表复制公钥：%w", path, err)
	}
	return Entry{Path: path, File: path, Algorithm: key.Type(), HasPrivate: true, PublicKey: strings.TrimSpace(string(pub)), Fingerprint: ssh.FingerprintSHA256(key)}, nil
}
func creationError(err error) error {
	if errors.Is(err, os.ErrExist) {
		return errors.New("同名私钥或公钥已存在，请更换文件名")
	}
	return fmt.Errorf("创建密钥文件失败：%w", err)
}
