package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseLogLineClassifiesSourceAndLevel(t *testing.T) {
	event, ok := parseLogLine(`2026/11/25 10:52:19 tunnel tunnel-lswxwse status=connected retry=0 error=""`)
	if !ok {
		t.Fatal("line was rejected")
	}
	if event.Time != "11/25 10:52:19" || event.Level != "INFO" || event.Source != "tunnel" {
		t.Fatalf("event = %+v", event)
	}
	event, _ = parseLogLine(`2026/11/25 10:52:20 browserhost exited: read pipe: failed`)
	if event.Level != "ERROR" || event.Source != "browser" {
		t.Fatalf("failure event = %+v", event)
	}
	event, _ = parseLogLine(`2026/11/25 10:52:21 tunnel proxy started: addr=127.0.0.1:1`)
	if event.Source != "network" {
		t.Fatalf("proxy source = %+v", event)
	}
}

func TestReadLogTailKeepsNewestLines(t *testing.T) {
	path := filepath.Join(t.TempDir(), "app.log")
	content := ""
	for i := 0; i < 5; i++ {
		content += "2026/11/25 10:00:0" + string(rune('0'+i)) + " line " + string(rune('0'+i)) + "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	events := readLogTail(path, 2)
	if len(events) != 2 || events[0].Text != "line 3" || events[1].Text != "line 4" {
		t.Fatalf("tail = %+v", events)
	}
}

func TestParseLogLineClassifiesCurrentRuntimeSources(t *testing.T) {
	for line, source := range map[string]string{
		"server session srv_a: ready":    "server",
		"route session brw:b: retrying":  "route",
		"forward:error: listener failed": "forward",
		"routeproxy[test] test passed":   "proxy",
		"browserhost[local]: ready":      "browser",
	} {
		if event, ok := parseLogLine(line); !ok || event.Source != source {
			t.Errorf("%q source = %q, want %q", line, event.Source, source)
		}
	}
}
