package atomicfile

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

// A child exits after flushing and closing the staging handle, on either side
// of the rename. No deferred cleanup from the interrupted writer can run.
func TestSecretPublicationAfterProcessExit(t *testing.T) {
	if phase := os.Getenv("SHANSHUI_TEST_EXPORT_EXIT"); phase != "" {
		root := os.Getenv("SHANSHUI_TEST_EXPORT_FIXTURE")
		err := publishSecret(filepath.Join(root, "destination", "chosen.txt"), []byte("new fixture"), filepath.Join(root, "ledger"), func(tmp, path string) error {
			if phase == "after" {
				if err := Replace(tmp, path); err != nil {
					return err
				}
			}
			os.Exit(83)
			return nil
		})
		t.Fatalf("child did not reach publication: %v", err)
	}
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, "destination")
			ledger := filepath.Join(root, "ledger")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"chosen.txt", "unrelated.txt", ".shanshui-export-unrelated.tmp"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestSecretPublicationAfterProcessExit$")
			cmd.Env = append(os.Environ(), "SHANSHUI_TEST_EXPORT_EXIT="+phase, "SHANSHUI_TEST_EXPORT_FIXTURE="+root)
			out, err := cmd.CombinedOutput()
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 83 {
				t.Fatalf("child: %v %s", err, out)
			}
			if phase == "before" {
				if err = os.Rename(dir, dir+"-offline"); err != nil {
					t.Fatal(err)
				}
				if err = CleanExports(ledger); err == nil {
					t.Fatal("missing destination discarded its cleanup intent")
				}
				markers, err := os.ReadDir(ledger)
				if err != nil || len(markers) != 1 {
					t.Fatalf("pending markers: %v %v", markers, err)
				}
				if err = os.Rename(dir+"-offline", dir); err != nil {
					t.Fatal(err)
				}
			}
			for range 2 {
				if err = CleanExports(ledger); err != nil {
					t.Fatal(err)
				}
			}
			files, err := os.ReadDir(dir)
			if err != nil || len(files) != 3 {
				t.Fatalf("destination: %v, %v", files, err)
			}
			for _, f := range files {
				want := "original"
				if f.Name() == "chosen.txt" && phase == "after" {
					want = "new fixture"
				}
				b, err := os.ReadFile(filepath.Join(dir, f.Name()))
				if err != nil || string(b) != want {
					t.Fatalf("unexpected %s, err=%v", f.Name(), err)
				}
			}
			records, err := os.ReadDir(ledger)
			if err != nil || len(records) != 0 {
				t.Fatalf("cleanup left records: %v %v", records, err)
			}
		})
	}
}

func TestCreateHasOneWinner(t *testing.T) {
	p := filepath.Join(t.TempDir(), "new")
	var wg sync.WaitGroup
	start := make(chan struct{})
	win := make(chan string, 2)
	for _, value := range []string{"first", "second"} {
		wg.Go(func() {
			<-start
			err := Create(p, []byte(value))
			if err == nil {
				win <- value
			} else if !errors.Is(err, os.ErrExist) {
				t.Errorf("create: %v", err)
			}
		})
	}
	close(start)
	wg.Wait()
	close(win)
	if len(win) != 1 {
		t.Fatalf("%d successful writers", len(win))
	}
	b, err := os.ReadFile(p)
	if err != nil || string(b) != <-win {
		t.Fatal("winning file changed", err)
	}
}

func TestCleanupLeavesRedirectedDirectoryAlone(t *testing.T) {
	base := t.TempDir()
	external := t.TempDir()
	ledger := filepath.Join(base, "ledger")
	dir := filepath.Join(base, "output")
	for _, p := range []string{ledger, dir} {
		if err := os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	original, err := exportDirectoryName(root)
	root.Close()
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(ledger, "fixture.pending")
	if err = os.WriteFile(marker, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	victim := filepath.Join(external, ".shanshui-export-fixture.tmp")
	if err = os.WriteFile(victim, []byte("leave intact"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(dir, dir+"-original"); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(external, dir); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		// Junctions are available on Windows without the symlink creation privilege.
		cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `New-Item -ErrorAction Stop -ItemType Junction -Path $env:STAGING_FIXTURE_LINK -Target $env:STAGING_FIXTURE_TARGET | Out-Null`)
		cmd.Env = append(os.Environ(), "STAGING_FIXTURE_LINK="+dir, "STAGING_FIXTURE_TARGET="+external)
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("create fixture junction: %v %s", e, out)
		}
	}
	if CleanExports(ledger) == nil {
		t.Fatal("redirected cleanup was accepted")
	}
	b, err := os.ReadFile(victim)
	if err != nil || string(b) != "leave intact" {
		t.Fatal("followed a redirected directory")
	}
	if _, err = os.Stat(marker); err != nil {
		t.Fatal("forgot original cleanup record", err)
	}
}
