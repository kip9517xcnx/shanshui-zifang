package browserclient

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPasswordImportReadySendsOnlyInstanceCheck(t *testing.T) {
	wire, err := os.CreateTemp(t.TempDir(), "command")
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	h := Host{instanceID: "A", cmd: &exec.Cmd{Process: new(os.Process)}, stdin: wire, events: make(chan event, 1)}
	if _, err := h.PasswordImportReady("B"); err == nil {
		t.Fatal("cross-instance readiness query accepted")
	}
	for i, want := range []bool{false, true} {
		h.events <- event{ID: int64(i + 1), Event: "password-import-ready", TunnelID: "A", OK: want}
		if got, err := h.PasswordImportReady("A"); err != nil || got != want {
			t.Fatalf("got readiness %v, %v, want %v", got, err, want)
		}
	}
	if _, err := wire.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(wire)
	for i := 1; i <= 2; i++ {
		var c command
		if err := decoder.Decode(&c); err != nil {
			t.Fatal(err)
		}
		if c.ID != int64(i) || c.Cmd != "check-password-import" || c.Identity != "A" || c.URL != "" || c.Username != "" || c.Password != "" {
			t.Fatalf("invalid readiness command %d", i)
		}
	}
}

func TestThemeBroadcastUsesBoundInstanceOnTheWire(t *testing.T) {
	for _, id := range []string{"browser-a", "browser-b", ""} {
		wire, err := os.CreateTemp(t.TempDir(), "command")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { wire.Close() })
		h := Host{instanceID: id, cmd: &exec.Cmd{Process: new(os.Process)}, stdin: wire, events: make(chan event, 1)}
		h.events <- event{ID: 1, Event: "theme-updated", TunnelID: id}
		if err := h.UpdateTheme("dark"); err != nil {
			t.Fatal(err)
		}
		if _, err := wire.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		var c command
		if err := json.NewDecoder(wire).Decode(&c); err != nil {
			t.Fatal(err)
		}
		if c.Cmd != "tunnel-theme" || c.Identity != id || c.Theme != "dark" {
			t.Fatalf("theme command for %q: %+v", id, c)
		}
	}
}

func TestTabClosedPreservesPresetAndLegacyIdentity(t *testing.T) {
	h := &Host{instanceID: "A", states: make(chan TunnelState, 4), events: make(chan event),
		sessionChoices: make(chan SessionChoice), addSiteRequests: make(chan AddSiteRequest)}
	h.readLoop(strings.NewReader(`{"event":"tab-closed","tunnelId":"B","siteId":"foreign"}
{"event":"tab-closed","tunnelId":"A","tabName":"same","siteId":"preset","siteStillOpen":true}
{"event":"tab-closed","tunnelId":"A","tabName":"same","siteId":""}
{"event":"tab-closed","tunnelId":"A","tabName":"same"}
`))
	preset, unsaved, legacy := <-h.states, <-h.states, <-h.states
	if !preset.TabClosed || !preset.SiteStillOpen || preset.SiteID == nil || *preset.SiteID != "preset" ||
		unsaved.SiteID == nil || *unsaved.SiteID != "" || legacy.SiteID != nil || legacy.TabName != "same" {
		t.Fatal("misidentified closure", preset, unsaved, legacy)
	}
	if _, ok := <-h.states; ok {
		t.Fatal("accepted foreign close")
	}
}

func TestReadLoopSeparatesAddSiteRequestFromCommandReply(t *testing.T) {
	host := &Host{
		events:          make(chan event, 2),
		states:          make(chan TunnelState),
		sessionChoices:  make(chan SessionChoice),
		addSiteRequests: make(chan AddSiteRequest, 1),
	}
	const messages = `{"event":"add-site-request","tunnelId":"browser-a","url":"https://example.test/docs?q=a%20b&lang=zh#intro","title":"站点 \"A\""}
{"id":17,"event":"tunnel-opened","ok":true}
`
	host.readLoop(strings.NewReader(messages))
	want := AddSiteRequest{BrowserID: "browser-a", URL: "https://example.test/docs?q=a%20b&lang=zh#intro", Title: `站点 "A"`}
	requests := host.AddSiteRequests()
	select {
	case got, open := <-requests:
		if !open || got != want {
			t.Fatalf("add-site request = %#v, open = %t, want %#v", got, open, want)
		}
	default:
		t.Fatal("missing add-site request")
	}
	select {
	case _, open := <-requests:
		if open {
			t.Fatal("unexpected second add-site request")
		}
	default:
		t.Fatal("add-site subscription remained open after EOF")
	}
	select {
	case reply := <-host.events:
		if reply.ID != 17 || reply.Event != "tunnel-opened" || !reply.OK {
			t.Fatalf("unexpected command reply: %+v", reply)
		}
	default:
		t.Fatal("missing command reply")
	}
}

func TestInstancePipeRejectsForeignEventsAndCommands(t *testing.T) {
	h := &Host{instanceID: "A", states: make(chan TunnelState, 4), events: make(chan event, 4),
		sessionChoices: make(chan SessionChoice, 4), addSiteRequests: make(chan AddSiteRequest, 4)}
	h.readLoop(strings.NewReader(`{"event":"tabs-snapshot","tunnelId":"B","tabs":[]}
{"event":"session-choice","tunnelId":"B","restore":true}
{"event":"add-site-request","url":"https://unbound.invalid/"}
{"event":"add-site-request","tunnelId":"A","url":"https://a.invalid/"}
`))
	if _, ok := <-h.states; ok {
		t.Fatal("foreign snapshot delivered")
	}
	if _, ok := <-h.sessionChoices; ok {
		t.Fatal("foreign session decision delivered")
	}
	if got := <-h.addSiteRequests; got.BrowserID != "A" {
		t.Fatalf("unexpected event: %+v", got)
	}
	if _, ok := <-h.addSiteRequests; ok {
		t.Fatal("unscoped site request delivered")
	}
	if err := h.CloseTunnel("B"); err == nil || !strings.Contains(err.Error(), "实例") {
		t.Fatalf("cross-instance command: %v", err)
	}
}

func TestDuplicateTabDomainEventsCarryTargetID(t *testing.T) {
	h := &Host{instanceID: "A", states: make(chan TunnelState), events: make(chan event),
		prompts: make(chan DomainPrompt, 2), choices: make(chan DomainChoice, 1),
		sessionChoices: make(chan SessionChoice), addSiteRequests: make(chan AddSiteRequest)}
	h.readLoop(strings.NewReader(`{"event":"domain-prompt","tunnelId":"A","tabId":"t1","tabName":"站点","host":"other.test","url":"https://other.test/"}
{"event":"domain-prompt","tunnelId":"A","tabId":"t2","tabName":"站点","host":"other.test","url":"https://other.test/"}
{"event":"domain-choice","tunnelId":"A","tabId":"t2","tabName":"站点","host":"other.test","url":"https://other.test/","decision":"deny"}
`))
	if first, second, choice := <-h.prompts, <-h.prompts, <-h.choices; first.TabID != "t1" || second.TabID != "t2" || choice.TabID != second.TabID {
		t.Fatalf("lost target ID: original=%q duplicate=%q choice=%q", first.TabID, second.TabID, choice.TabID)
	}
}

func TestControllerEOFReleasesStartupAndQueuedCommands(t *testing.T) {
	wire, err := os.CreateTemp(t.TempDir(), "commands")
	if err != nil {
		t.Fatal(err)
	}
	defer wire.Close()
	h := &Host{cmd: &exec.Cmd{Process: new(os.Process)}, stdin: wire,
		events: make(chan event, 1), states: make(chan TunnelState, 1),
		sessionChoices: make(chan SessionChoice), addSiteRequests: make(chan AddSiteRequest)}
	// A terminated control stream may precede the child process exit notification.
	h.readLoop(strings.NewReader(`{"event":"tunnel-closed","tunnelId":"A"}`))
	if err := h.waitReady(100 * time.Millisecond); err == nil || !strings.Contains(err.Error(), "exited") {
		t.Errorf("startup did not observe EOF: %v", err)
	}
	if state, ok := <-h.TunnelStates(); !ok || !state.Closed || state.TunnelID != "A" {
		t.Fatal("last window close notification lost")
	}
	finished := make(chan error, 1)
	go func() { finished <- h.OpenTunnel("A", "fixture", "local") }()
	select {
	case err := <-finished:
		if err == nil || !strings.Contains(err.Error(), "exited") {
			t.Fatalf("queued command did not observe EOF: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("command still waiting for a reply after EOF")
	}
}
