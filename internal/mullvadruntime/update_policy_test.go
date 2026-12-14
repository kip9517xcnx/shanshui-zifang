package mullvadruntime

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestManagedUpdatePolicyOnlyOnBrowserTree(t *testing.T) {
	release := fixtureRelease("test")
	dir := t.TempDir()
	if err := fixtureRuntime(dir, release); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "distribution"), 0755); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 3 {
		group.Go(func() {
			v, err := verifyRuntime(dir, release, nil)
			if err == nil {
				defer v.Close()
				err = v.PinUpdatePolicy()
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	name := filepath.Join(dir, filepath.FromSlash(updatePolicyPath))
	data, err := os.ReadFile(name)
	if err != nil || string(data) != updatePolicy {
		t.Fatalf("managed policy: %q, %v", data, err)
	}
	if err := checkRelease(dir, release); err != nil {
		t.Fatalf("managed browser failed verification: %v", err)
	}
	if v, err := VerifyApplication(dir, release.Files); err == nil {
		v.Close()
		t.Fatal("derived application unexpectedly accepted the browser policy")
	}
	bad := []byte("{}")
	if err := os.WriteFile(name, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(dir, release); err == nil {
		t.Fatal("modified policy passed verification")
	}
	if got, err := os.ReadFile(name); err != nil || string(got) != string(bad) {
		t.Fatal("modified policy was overwritten", err)
	}
}
