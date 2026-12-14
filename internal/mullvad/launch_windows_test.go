//go:build windows

package mullvad

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

// Run the test executable as a launcher with a waiting child, so Windows
// itself supplies the parent IDs and creation times for all three generations.
func TestWindowLaunchProcessTree(t *testing.T) {
	const role = "SHANSHUI_TEST_WINDOW_PROCESS_ROLE"
	const run = "-test.run=^TestWindowLaunchProcessTree$"
	if mode := os.Getenv(role); mode != "" {
		if mode == "launcher" {
			child := exec.Command(os.Args[0], run)
			child.Env = append(os.Environ(), role+"=browser")
			child.Stdin, child.Stdout = os.Stdin, os.Stdout
			if err := child.Run(); err != nil {
				t.Fatal(err)
			}
			return
		}
		fmt.Fprintln(os.Stdout, os.Getpid())
		var stop [1]byte
		_, _ = os.Stdin.Read(stop[:])
		return
	}

	launcher := exec.CommandContext(t.Context(), os.Args[0], run)
	launcher.Env = append(os.Environ(), role+"=launcher")
	input, err := launcher.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := launcher.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := launcher.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { input.Close(); _ = launcher.Wait() })
	var browserPID uint32
	if _, err := fmt.Fscan(output, &browserPID); err != nil {
		t.Fatal(err)
	}
	self, err := os.FindProcess(os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	defer self.Release()
	browser, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, browserPID)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(browser)
	if err := verifyLaunchProcess(browser, browserPID, launcher.Process); err != nil {
		t.Fatalf("direct child: %v", err)
	}
	if err := verifyLaunchProcess(browser, browserPID, self); err != nil {
		t.Fatalf("grandchild: %v", err)
	}
	if err := verifyLaunchProcess(windows.CurrentProcess(), uint32(os.Getpid()), self); err != nil {
		t.Fatalf("same process: %v", err)
	}
	if err := verifyLaunchProcess(windows.CurrentProcess(), uint32(os.Getpid()), launcher.Process); err == nil {
		t.Fatal("unrelated to launch tree was accepted")
	}
	if err := verifyWindowProcess(0, browser, int(browserPID), self.Pid, os.Args[0]); err == nil || !strings.Contains(err.Error(), "窗口句柄") {
		t.Fatalf("unowned HWND accepted: %v", err)
	}
}
