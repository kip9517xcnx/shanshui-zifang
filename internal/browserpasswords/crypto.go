//go:build windows

package browserpasswords

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

var errUnsupportedFormat = errors.New("unsupported WebView2 password encryption format")

type localStateFile struct {
	OSCrypt struct {
		EncryptedKey         string `json:"encrypted_key"`
		AppBoundEncryptedKey string `json:"app_bound_encrypted_key"`
	} `json:"os_crypt"`
}

// loadOSCryptKey reads the DPAPI-wrapped AES key that Chromium/WebView2 uses
// for Login Data password_value blobs in one tunnel profile.
func loadOSCryptKey(dataDir, tunnelID string) ([]byte, error) {
	raw, err := os.ReadFile(localStatePath(dataDir, tunnelID))
	if err != nil {
		return nil, fmt.Errorf("读取浏览器密钥失败：%w", err)
	}
	var state localStateFile
	if err := json.Unmarshal(raw, &state); err != nil {
		return nil, fmt.Errorf("解析浏览器密钥失败：%w", err)
	}
	if state.OSCrypt.EncryptedKey == "" {
		if state.OSCrypt.AppBoundEncryptedKey != "" {
			return nil, fmt.Errorf("%w：此 WebView2 版本使用应用绑定加密", errUnsupportedFormat)
		}
		return nil, fmt.Errorf("浏览器配置里没有密码加密密钥")
	}
	key, err := base64.StdEncoding.DecodeString(state.OSCrypt.EncryptedKey)
	if err != nil {
		return nil, fmt.Errorf("解码浏览器密钥失败：%w", err)
	}
	if bytes.HasPrefix(key, []byte("DPAPI")) {
		key = key[len("DPAPI"):]
	}
	plain, err := securestore.Unprotect(key)
	if err != nil {
		return nil, fmt.Errorf("解密浏览器密钥失败：%w", err)
	}
	if len(plain) != 32 {
		return nil, fmt.Errorf("浏览器密钥长度异常：%d", len(plain))
	}
	return plain, nil
}

// decryptPasswordValue handles Chromium's v10 AES-256-GCM format and the
// legacy DPAPI-only format. App-bound v20 values are reported as unsupported
// rather than guessed.
func decryptPasswordValue(key, value []byte) (string, error) {
	if len(value) == 0 {
		return "", fmt.Errorf("密码内容为空")
	}
	if bytes.HasPrefix(value, []byte("v20")) || bytes.HasPrefix(value, []byte("v21")) {
		return "", fmt.Errorf("%w：应用绑定加密", errUnsupportedFormat)
	}
	if bytes.HasPrefix(value, []byte("v10")) {
		if len(value) < 3+12+16 {
			return "", fmt.Errorf("密码格式不完整")
		}
		nonce := value[3:15]
		sealed := value[15:]
		block, err := aes.NewCipher(key)
		if err != nil {
			return "", err
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			return "", err
		}
		plain, err := gcm.Open(nil, nonce, sealed, nil)
		if err != nil {
			return "", fmt.Errorf("解密密码失败：%w", err)
		}
		return string(plain), nil
	}
	plain, err := securestore.Unprotect(value)
	if err != nil {
		return "", fmt.Errorf("解密密码失败：%w", err)
	}
	return string(plain), nil
}
