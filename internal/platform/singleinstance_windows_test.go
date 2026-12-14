//go:build windows

package platform

import (
	"path/filepath"
	"testing"
)

func TestSingleInstance(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "data")
	release, already, err := AcquireSingleInstance(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if already {
		t.Fatal("unexpected pre-existing instance")
	}
	if release == nil {
		t.Fatal("missing release func")
	}

	secondRelease, secondAlready, err := AcquireSingleInstance(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if !secondAlready {
		t.Fatal("second instance was not rejected")
	}
	if secondRelease != nil {
		t.Fatal("second instance returned a release func")
	}

	release()
	thirdRelease, thirdAlready, err := AcquireSingleInstance(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if thirdAlready {
		t.Fatal("mutex was not released")
	}
	thirdRelease()
}
