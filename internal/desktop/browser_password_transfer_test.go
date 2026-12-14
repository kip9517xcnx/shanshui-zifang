package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/passwordcsv"
)

type passwordTransferFixture struct {
	commands []string
	replies  []map[string]any
}

func (f *passwordTransferFixture) ReceiveJSON(out any) error {
	if len(f.commands) == 0 {
		return io.EOF
	}
	command := f.commands[0]
	f.commands = f.commands[1:]
	return json.Unmarshal([]byte(command), out)
}

func (f *passwordTransferFixture) SendJSON(value any) error {
	f.replies = append(f.replies, value.(map[string]any))
	return nil
}

func TestPasswordExportSelectionConfirmCancelRemoveAndSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "passwords.csv")
	ledger := filepath.Join(t.TempDir(), "pending")
	views := []transferLoginView{{ID: "a", URL: "https://a.invalid", Name: "alice"}, {ID: "b", URL: "https://b.invalid", Name: "bob"}, {ID: "denied", URL: "https://c.invalid", Name: "other"}}
	frames := &passwordTransferFixture{commands: []string{
		`{"action":"add","id":"denied"}`, `{"action":"save"}`,
		`{"action":"add","id":"a"}`, `{"action":"add","id":"b"}`, `{"action":"remove","id":"a"}`, `{"action":"save"}`, `{"action":"save"}`,
	}}
	var confirmed, read []string
	choices := 0
	checkNoFile := func() {
		t.Helper()
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("CSV published before file selection")
		}
	}
	err := runPasswordExport(frames, views, ledger, func() error { return nil }, func(row transferLoginView) bool {
		checkNoFile()
		confirmed = append(confirmed, row.ID)
		return row.ID != "denied"
	}, func(id string) (string, error) { read = append(read, id); return "synthetic," + id, nil }, func() (string, error) {
		checkNoFile()
		choices++
		if choices == 1 {
			return "", nil
		}
		return path, nil
	})
	if err != nil || choices != 2 || !slices.Equal(confirmed, []string{"denied", "a", "b"}) || !slices.Equal(read, []string{"a", "b"}) {
		t.Fatal("unexpected authorization, reads or save", err)
	}
	if len(frames.replies) != 8 || frames.replies[1]["addCancelled"] != "denied" || frames.replies[2]["error"] == nil || frames.replies[5]["removed"] != "a" || frames.replies[6]["cancelled"] != true || frames.replies[7]["exported"] != 1 {
		t.Fatal("incorrect transfer acknowledgement")
	}
	jsonReplies, _ := json.Marshal(frames.replies)
	if strings.Contains(string(jsonReplies), "synthetic,") {
		t.Fatal("private stream received a cleartext export value")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := passwordcsv.Read(f)
	if err != nil || !slices.Equal(rows, []passwordcsv.Entry{{URL: views[1].URL, Username: "bob", Password: "synthetic,b"}}) {
		t.Fatal("selected CSV contents were not retained", err)
	}
}

func TestPasswordExportRechecksIdentityAfterSavePicker(t *testing.T) {
	path := filepath.Join(t.TempDir(), "passwords.csv")
	f := &passwordTransferFixture{commands: []string{`{"action":"add","id":"a"}`, `{"action":"save"}`}}
	allowed := true
	ended := errors.New("fixture locked")
	err := runPasswordExport(f, []transferLoginView{{ID: "a", URL: "https://a.invalid"}}, t.TempDir(), func() error {
		if !allowed {
			return ended
		}
		return nil
	}, func(transferLoginView) bool { return true }, func(string) (string, error) { return "synthetic", nil }, func() (string, error) { allowed = false; return path, nil })
	if !errors.Is(err, ended) {
		t.Fatal(err)
	}
	if _, e := os.Stat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("file published after scope changed")
	}
}

func TestPasswordCSVPreviewContainsOnlyMetadataAndMarksConflicts(t *testing.T) {
	entries := []passwordcsv.Entry{{URL: "https://example.test", Username: "one", Password: "synthetic-value"}, {URL: "https://example.test", Username: "two", Password: "synthetic-value"}, {URL: "https://example.test", Username: "two", Password: "synthetic-value"}}
	views := passwordImportPreview(entries, []BrowserPasswordView{{Origin: "https://example.test:443", Username: "one"}})
	if len(views) != 3 || !views[0].Duplicate || views[1].Duplicate || !views[2].Duplicate || views[1].ID != "2" {
		t.Fatal("unexpected import preview")
	}
	raw, err := json.Marshal(views)
	if err != nil || strings.Contains(string(raw), "synthetic-value") {
		t.Fatal("preview returned a secret or cannot be serialized")
	}
}

func TestPasswordImportRequiresLiveTargetBeforePicker(t *testing.T) {
	f := &passwordTransferFixture{commands: []string{`{"action":"check"}`}}
	checks := 0
	err := awaitPasswordImportTarget(f, func() error { return nil }, func() error {
		checks++
		if checks == 1 {
			return errors.New("browser unavailable")
		}
		return nil
	})
	if err != nil || checks != 2 || len(f.replies) != 2 || f.replies[0]["waiting"] != "browser unavailable" || f.replies[1]["choosing"] != true {
		t.Fatalf("unexpected check results: %#v, %v", f.replies, err)
	}
	locked := errors.New("management session ended")
	f = &passwordTransferFixture{commands: []string{`{"action":"check"}`}}
	err = awaitPasswordImportTarget(f, func() error {
		if len(f.replies) != 0 {
			return locked
		}
		return nil
	}, func() error { return errors.New("browser unavailable") })
	if !errors.Is(err, locked) || len(f.replies) != 1 {
		t.Fatal("retry started a picker after lock")
	}
	f = &passwordTransferFixture{}
	var sessionErr error
	err = awaitPasswordImportTarget(f, func() error { return sessionErr }, func() error {
		sessionErr = locked
		return nil
	})
	if !errors.Is(err, locked) || len(f.replies) != 0 {
		t.Fatal("opened picker after session changed while waiting for host")
	}
}

func TestPasswordImportRetryKeepsConfirmedRowsAndCounts(t *testing.T) {
	entries := []passwordcsv.Entry{
		{URL: "https://example.test", Username: "one", Password: "synthetic-first"},
		{URL: "https://example.test", Username: "two", Password: "synthetic-duplicate"},
		{URL: "https://example.test", Username: "three", Password: "synthetic-retry"},
		{URL: "https://example.test", Username: "four", Password: "synthetic-last"},
	}
	f := &passwordTransferFixture{commands: []string{
		`{"action":"import","ids":["1","1","2","3","4"]}`,
		`{"action":"import","ids":["2","3","4","1"]}`,
	}}
	var written []string
	err := runPasswordImport(f, entries, nil, func() error { return nil }, func(e passwordcsv.Entry) (bool, error) {
		written = append(written, e.Username)
		if len(written) == 3 {
			return false, errors.New("browser closed")
		}
		return e.Username != "two", nil
	})
	if err != nil || !slices.Equal(written, []string{"one", "two", "three", "three", "four"}) || len(f.replies) != 3 {
		t.Fatalf("unexpected writes: %v, %v", written, err)
	}
	partial, done := f.replies[1], f.replies[2]
	completed := partial["completed"].(map[string]string)
	if partial["error"] == nil || len(completed) != 2 || completed["1"] != "imported" || completed["2"] != "skipped" || partial["imported"] != 1 || partial["skipped"] != 1 {
		t.Fatalf("invalid partial reply: %v", partial)
	}
	if done["done"] != true || done["imported"] != 3 || done["skipped"] != 1 {
		t.Fatalf("invalid final counts: %v", done)
	}
	raw, err := json.Marshal(f.replies)
	if err != nil || strings.Contains(string(raw), "synthetic-") {
		t.Fatal("import acknowledgement leaked a value")
	}
}

func TestPasswordImportValidatesAllSelectionsBeforeWriting(t *testing.T) {
	f := &passwordTransferFixture{commands: []string{`{"action":"import","ids":["1","invalid"]}`}}
	entries := []passwordcsv.Entry{{URL: "https://example.test", Username: "one", Password: "synthetic"}}
	err := runPasswordImport(f, entries, nil, func() error { return nil }, func(passwordcsv.Entry) (bool, error) {
		t.Fatal("import began with invalid selection")
		return false, nil
	})
	if err == nil {
		t.Fatal("invalid selection accepted")
	}
}
