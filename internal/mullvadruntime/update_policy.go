package mullvadruntime

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const updatePolicyPath = "distribution/policies.json"
const updatePolicy = `{"policies":{"DisableAppUpdate":true}}`

var updatePolicyDigest = fmt.Sprintf("%x", sha256.Sum256([]byte(updatePolicy)))

// PinUpdatePolicy operates only on a verified official browser tree. Gecko reads
// this policy from the runtime's distribution directory even with a custom -app.
func (v *VerifiedRuntime) PinUpdatePolicy() error {
	// Keep the destination directory pinned across creation, including on Windows
	// where junctions could otherwise redirect a policy write outside the install.
	if err := v.pin("distribution", true, ""); err != nil {
		return err
	}
	if err := v.pinExistingPolicy(); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	destination := filepath.Join(v.Directory, filepath.FromSlash(updatePolicyPath))
	if err := createUpdatePolicy(destination); err != nil && !errors.Is(err, os.ErrExist) && !policyCreationBusy(err) {
		return fmt.Errorf("安装内核更新策略失败：%w", err)
	}
	return v.pinExistingPolicy()
}

func (v *VerifiedRuntime) pinExistingPolicy() error {
	deadline := time.Now().Add(time.Second)
	for {
		err := v.pin(updatePolicyPath, false, updatePolicyDigest)
		if !policyCreationBusy(err) || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
