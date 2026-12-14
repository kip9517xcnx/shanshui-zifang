package profile

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

const pendingRestoreSuffix = ".restore-pending"
const verifiedRestore = "SHANSHUI-RESTORE-1\n"

func validateBackup(encrypted []byte, password string) error {
	var plain []byte
	var err error
	if portablevault.IsPortable(encrypted) {
		if password == "" {
			return errors.New("请输入此备份的主密码")
		}
		plain, err = portablevault.Open(encrypted, password)
	} else {
		plain, err = securestore.Unprotect(encrypted)
	}
	if err != nil {
		return errors.New("备份无法解密，请检查密码、Windows 用户或文件完整性")
	}
	defer clear(plain)
	var state State
	if json.Unmarshal(plain, &state) != nil || state.Version < 1 || state.Version > schemaVersion {
		return errors.New("备份内容无效或版本不受支持")
	}
	return nil
}

// Keep the first named backup. A different snapshot gets its own name, so
// retrying a restore cannot overwrite a previously usable rollback copy.
func preserveSnapshot(backup string, raw []byte) error {
	err := atomicfile.CreateOrVerify(backup, raw)
	if errors.Is(err, os.ErrExist) {
		sum := sha256.Sum256(raw)
		history := strings.TrimSuffix(backup, ".bak") + "-" + hex.EncodeToString(sum[:8]) + ".bak"
		return atomicfile.CreateOrVerify(history, raw)
	}
	return err
}

// A portable candidate needs its original password only when it is scheduled.
// A DPAPI proof identifies those exact validated bytes. Keying it by digest
// keeps an older pending restore valid if re-scheduling is interrupted.
func restoreProof(path string, data []byte) (string, []byte) {
	sum := sha256.Sum256(data)
	return path + pendingRestoreSuffix + "." + hex.EncodeToString(sum[:]) + ".verified", append([]byte(verifiedRestore), sum[:]...)
}
func StageRestore(path string, encrypted []byte, password string) error {
	if err := validateBackup(encrypted, password); err != nil {
		return err
	}
	if portablevault.IsPortable(encrypted) {
		marker, message := restoreProof(path, encrypted)
		proof, err := securestore.Protect(message)
		if err != nil {
			return err
		}
		if err = atomicfile.Write(marker, proof); err != nil {
			return err
		}
	}
	return atomicfile.Write(path+pendingRestoreSuffix, encrypted)
}
func ApplyPendingRestore(path string) error {
	pending := path + pendingRestoreSuffix
	candidate, err := os.ReadFile(pending)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var marker string
	if portablevault.IsPortable(candidate) {
		var message []byte
		marker, message = restoreProof(path, candidate)
		raw, err := os.ReadFile(marker)
		if err != nil {
			return errors.New("待恢复备份尚未验证，请重新选择备份并输入其主密码")
		}
		proof, err := securestore.Unprotect(raw)
		if err != nil || !bytes.Equal(proof, message) {
			return errors.New("待恢复的可移植备份校验失败")
		}
	} else if err := validateBackup(candidate, ""); err != nil {
		return err
	}
	current, err := os.ReadFile(path)
	switch {
	case err == nil && !bytes.Equal(current, candidate):
		if err := preserveSnapshot(path+".pre-restore.bak", current); err != nil {
			return fmt.Errorf("备份当前配置：%w", err)
		}
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	// Publish and consume in ONE durable rename. Subsequent changes can never be
	// rolled back by replaying the same pending operation on the following boot.
	if err := atomicfile.Replace(pending, path); err != nil {
		return fmt.Errorf("替换当前配置：%w", err)
	}
	if marker != "" {
		_ = os.Remove(marker)
	}
	return nil
}
