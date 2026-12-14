//go:build windows

package browserpasswords

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
	"golang.org/x/sys/windows"
)

type firefoxLogin struct {
	GUID      string `json:"guid"`
	Hostname  string `json:"hostname"`
	Username  string `json:"encryptedUsername"`
	Password  string `json:"encryptedPassword"`
	LastUsed  int64  `json:"timeLastUsed"`
	TimesUsed int64  `json:"timesUsed"`
}

// NSS uses process-global state. Its lifetime is confined to these reads.
var nssMu sync.Mutex

type secItem struct {
	Type   uint32
	Data   *byte
	Length uint32
}

func firefoxLogins(profile string) ([]firefoxLogin, error) {
	data, err := os.ReadFile(filepath.Join(profile, "logins.json"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var store struct {
		Logins []firefoxLogin `json:"logins"`
	}
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, err
	}
	return store.Logins, nil
}

func withNSS(profile, runtimeDir string, fn func(func(string) (string, error)) error) error {
	nssMu.Lock()
	defer nssMu.Unlock()
	// Load all bundled dependencies by verified absolute path, in dependency order.
	// Remaining (OS) imports are resolved from System32.
	names := []string{"mozglue.dll", "nss3.dll", "freebl3.dll", "softokn3.dll"}
	verified, err := mullvadruntime.VerifyLibraries(runtimeDir, names)
	if err != nil {
		return err
	}
	defer verified.Close()
	var dll windows.DLL
	for _, name := range names {
		h, err := windows.LoadLibraryEx(filepath.Join(verified.Directory, name), 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
		if err != nil {
			return fmt.Errorf("加载 Mullvad 密码组件 %s 失败：%w", name, err)
		}
		defer windows.FreeLibrary(h)
		if name == "nss3.dll" {
			dll.Handle = h
		}
	}
	init, err := dll.FindProc("NSS_Initialize")
	if err != nil {
		return err
	}
	shutdown, err := dll.FindProc("NSS_Shutdown")
	if err != nil {
		return err
	}
	decrypt, err := dll.FindProc("PK11SDR_Decrypt")
	if err != nil {
		return err
	}
	free, err := dll.FindProc("SECITEM_FreeItem")
	if err != nil {
		return err
	}
	directory, err := windows.BytePtrFromString("sql:" + profile)
	if err != nil {
		return err
	}
	// Only the built-in token and its read-only key database are needed for logins.
	const readOnly, noModuleDB, noRootInit = 0x01, 0x04, 0x10
	var empty byte
	if code, _, _ := init.Call(uintptr(unsafe.Pointer(directory)), uintptr(unsafe.Pointer(&empty)), uintptr(unsafe.Pointer(&empty)), uintptr(unsafe.Pointer(&empty)), readOnly|noModuleDB|noRootInit); int32(code) != 0 {
		return fmt.Errorf("无法读取 Mullvad 密钥资料")
	}
	defer shutdown.Call()
	return fn(func(encoded string) (string, error) {
		ciphertext, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(ciphertext) == 0 {
			return "", fmt.Errorf("密码条目格式无效")
		}
		input := secItem{Data: &ciphertext[0], Length: uint32(len(ciphertext))}
		var output secItem
		if code, _, _ := decrypt.Call(uintptr(unsafe.Pointer(&input)), uintptr(unsafe.Pointer(&output)), 0); int32(code) != 0 {
			return "", fmt.Errorf("Mullvad 密码解密失败，请确认资料完整且未设置浏览器主密码")
		}
		defer free.Call(uintptr(unsafe.Pointer(&output)), 0)
		plaintext := unsafe.Slice(output.Data, int(output.Length))
		value := string(plaintext)
		clear(plaintext)
		return value, nil
	})
}

func ListMullvad(profile, runtimeDir string) ([]Entry, error) {
	logins, err := firefoxLogins(profile)
	if err != nil || len(logins) == 0 {
		return nil, err
	}
	entries := make([]Entry, 0, len(logins))
	err = withNSS(profile, runtimeDir, func(decrypt func(string) (string, error)) error {
		for _, login := range logins {
			username, err := decrypt(login.Username)
			if err != nil {
				return err
			}
			host := login.Hostname
			if origin, err := url.Parse(host); err == nil {
				host = origin.Hostname()
			}
			entries = append(entries, Entry{ID: login.GUID, Origin: login.Hostname, Host: host, Username: username, LastUsed: time.UnixMilli(login.LastUsed), TimesUsed: login.TimesUsed})
		}
		return nil
	})
	return entries, err
}

func RevealMullvad(profile, runtimeDir, id string) (string, error) {
	logins, err := firefoxLogins(profile)
	if err != nil {
		return "", err
	}
	for _, login := range logins {
		if login.GUID != id {
			continue
		}
		var password string
		err := withNSS(profile, runtimeDir, func(decrypt func(string) (string, error)) error {
			var err error
			password, err = decrypt(login.Password)
			return err
		})
		return password, err
	}
	return "", fmt.Errorf("密码条目不存在或已被更新")
}
