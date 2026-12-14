package browserclient

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Use the test executable to exercise real Windows pipes without a browser.
func controllerFixture(t *testing.T, mode string) (*Host, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestControllerProcess$")
	cmd.Env = append(os.Environ(), "SHANSHUI_CONTROLLER_TEST_MODE="+mode)
	return startController(cmd, Options{InstanceID: "A"})
}

func TestControllerProcess(t *testing.T) {
	mode := os.Getenv("SHANSHUI_CONTROLLER_TEST_MODE")
	if mode == "" {
		t.Skip("only runs in the fixture process")
	}
	replies := json.NewEncoder(os.Stdout)
	largeState := event{Event: "state", TunnelID: "A", Status: strings.Repeat("x", 700000)}
	if mode == "startup-error" {
		for range 160 {
			_ = replies.Encode(event{Event: "state", TunnelID: "A"})
		}
		_ = replies.Encode(largeState)
		fmt.Fprintln(os.Stdout, `{"event":"error","error":"fixture initialization failed"}`)
		return
	}
	fmt.Fprintln(os.Stdout, `{"event":"ready"}`)
	switch mode {
	case "closed-output":
		os.Stdout.Close()
		time.Sleep(6 * time.Second)
		return
	case "close-during-write":
		var first [1]byte
		_, _ = os.Stdin.Read(first[:])
		os.Stdout.Close()
		time.Sleep(6 * time.Second)
		return
	case "blocked-write":
		time.Sleep(6 * time.Second)
		return
	}
	var request command
	if err := json.NewDecoder(os.Stdin).Decode(&request); err != nil {
		t.Fatal(err)
	}
	if mode == "graceful" {
		_ = replies.Encode(event{Event: "state", TunnelID: "A", Status: "closing"})
		_ = replies.Encode(event{ID: request.ID, Event: "closed", OK: true})
		var extra [1]byte
		if n, _ := os.Stdin.Read(extra[:]); n != 0 {
			t.Fatal("second command after shutdown")
		}
		_ = replies.Encode(event{Event: "tunnel-closed", TunnelID: "A"})
		return
	}
	if mode == "missing-reply" {
		time.Sleep(6 * time.Second)
		return
	}
	// Queue more states than fit in the public channel. Leave the parent
	// decoding a large frame while the process writes its final reply.
	for i := range 160 {
		_ = replies.Encode(event{Event: "state", TunnelID: "A", Status: fmt.Sprint(i)})
	}
	_ = replies.Encode(largeState)
	_ = replies.Encode(event{Event: "tunnel-closed", TunnelID: "A"})
	_ = replies.Encode(event{ID: request.ID, Event: "closed", OK: true})
}

func TestControllerDrainsReplyAndWindowEventsOnExit(t *testing.T) {
	h, err := controllerFixture(t, "final-reply")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.Close)
	if err := h.request("shutdown", "", "", "", "closed"); err != nil {
		t.Fatal("final command reply lost", err)
	}
	select {
	case <-h.WaitExit():
	case <-time.After(5 * time.Second):
		t.Fatal("child did not exit")
	}
	for i := range 160 {
		if state := <-h.TunnelStates(); state.Status != fmt.Sprint(i) {
			t.Fatal("state backlog out of order at", i)
		}
	}
	first, last := <-h.TunnelStates(), <-h.TunnelStates()
	if len(first.Status) != 700000 || !last.Closed || last.TunnelID != "A" {
		t.Fatal("final window events lost or out of order", len(first.Status), last.Closed, last.TunnelID)
	}
	if _, ok := <-h.TunnelStates(); ok {
		t.Error("state stream was not closed")
	}
}

func TestControllerKeepsStartupDiagnosticOnExit(t *testing.T) {
	h, err := controllerFixture(t, "startup-error")
	if h != nil {
		h.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "fixture initialization failed") {
		t.Fatalf("startup error replaced by process exit: %v", err)
	}
}

func TestControllerDisconnectInterruptsWrites(t *testing.T) {
	for _, mode := range []string{"closed-output", "close-during-write"} {
		t.Run(mode, func(t *testing.T) {
			h, err := controllerFixture(t, mode)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(h.kill)
			if mode == "closed-output" {
				select {
				case <-h.SessionChoices():
				case <-time.After(time.Second):
					t.Fatal("controller output did not close")
				}
			}
			results := make(chan error, 3)
			for range cap(results) {
				go func() { results <- h.OpenTunnel("A", strings.Repeat("x", 256*1024), "local") }()
			}
			deadline := time.After(time.Second)
			for range cap(results) {
				select {
				case err := <-results:
					if err == nil || !strings.Contains(err.Error(), "exited") || h.Alive() {
						t.Fatalf("command used a disconnected host: %v, alive=%v", err, h.Alive())
					}
				case <-deadline:
					t.Fatal("controller EOF did not release pending and queued writes")
				}
			}
			select {
			case <-h.WaitExit():
			case <-time.After(4 * time.Second):
				t.Fatal("disconnected child was not reaped")
			}
		})
	}
}

func TestControllerTimeoutCoversBlockedWriteAndMissingReply(t *testing.T) {
	for _, mode := range []string{"blocked-write", "missing-reply"} {
		t.Run(mode, func(t *testing.T) {
			h, err := controllerFixture(t, mode)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(h.kill)
			request := command{Cmd: "tunnel-open", Identity: "A"}
			if mode == "blocked-write" {
				request.TunnelName = strings.Repeat("x", 256*1024)
			}
			started := time.Now()
			_, err = h.commandWithTimeout(request, "tunnel-opened", 200*time.Millisecond)
			if err == nil || !strings.Contains(err.Error(), "timed out") || time.Since(started) > 2*time.Second {
				t.Fatalf("deadline failed after %v: %v", time.Since(started), err)
			}
			if h.Alive() || h.OpenTunnel("A", "retry", "local") == nil {
				t.Fatal("timed-out controller still accepted commands")
			}
			select {
			case <-h.WaitExit():
			case <-time.After(2 * time.Second):
				t.Fatal("timed-out controller did not exit")
			}
		})
	}
}

func TestConcurrentControllerClosePreservesFinalEvent(t *testing.T) {
	h, err := controllerFixture(t, "graceful")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(h.kill)
	done := make(chan struct{}, 3)
	for range cap(done) {
		go func() {
			h.Close()
			done <- struct{}{}
		}()
	}
	deadline := time.After(3 * time.Second)
	select {
	case state := <-h.TunnelStates():
		if state.Status != "closing" {
			t.Fatal("missing shutdown state")
		}
	case <-deadline:
		t.Fatal("missing shutdown request")
	}
	if err := h.OpenTunnel("A", "late", "local"); err == nil || h.next.Load() != 1 {
		t.Fatal("queued command wrote to a retiring controller", err)
	}
	for range cap(done) {
		select {
		case <-done:
		case <-deadline:
			t.Fatal("concurrent close stalled")
		}
	}
	if err := h.ExitError(); err != nil || h.Alive() {
		t.Fatal("controller did not exit gracefully", err)
	}
	if state := <-h.TunnelStates(); !state.Closed || state.TunnelID != "A" {
		t.Fatal("lost final state after stdin closed")
	}
}
