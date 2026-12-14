package desktop

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/bookmarkhtml"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBookmarkReselectionPreservesOrReplacesPreview(t *testing.T) {
	dir := t.TempDir()
	file := func(name, content string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := file("first.html", `<dl><a href="https://one.test/">one</a></dl>`)
	second := file("second.htm", `<dl><a href="https://two.test/">two</a></dl>`)
	invalid := file("invalid.html", `<p>no bookmarks</p>`)
	preview := func(input []bookmarkhtml.Bookmark) []bookmarkPreview {
		return bookmarkPreviews(route.Browser{ID: "b", RouteID: "r"}, nil, input, true)
	}
	run := func(paths, commands []string) ([]profile.Site, []map[string]any, error) {
		t.Helper()
		frames := &passwordTransferFixture{commands: commands}
		rows, err := selectBookmarksForImport(frames, func() error { return nil }, func() (string, error) {
			if len(paths) == 0 {
				t.Fatal("unexpected extra file picker")
			}
			path := paths[0]
			paths = paths[1:]
			return path, nil
		}, preview)
		return rows, frames.replies, err
	}
	const reselect = `{"reselect":true}`
	const selectFirst = `{"keys":["1/0"]}`
	rows, replies, err := run([]string{first, "", invalid}, []string{reselect, reselect, selectFirst})
	if err != nil || len(rows) != 1 || rows[0].Name != "one" || len(replies) != 3 || replies[0]["filename"] != "first.html" || replies[1]["retained"] != true || replies[2]["fileError"] == nil {
		t.Fatalf("original preview lost: %v, %v, %v", rows, replies, err)
	}
	rows, replies, err = run([]string{first, second}, []string{reselect, `{"keys":["2/0"]}`})
	if err != nil || len(rows) != 1 || rows[0].Name != "two" || len(replies) != 2 || replies[1]["filename"] != "second.htm" {
		t.Fatalf("replacement preview not selected: %v, %v, %v", rows, replies, err)
	}
	if _, _, err := run([]string{first, second}, []string{reselect, selectFirst}); err == nil {
		t.Fatal("stale selection accepted after file changed")
	}
	rows, replies, err = run([]string{""}, nil)
	if err != nil || rows != nil || len(replies) != 1 || replies[0]["cancelled"] != true {
		t.Fatal("initial cancellation did not end import")
	}
	locked := errors.New("management session ended")
	frames := &passwordTransferFixture{}
	_, err = selectBookmarksForImport(frames, func() error { return locked }, func() (string, error) { return first, nil }, preview)
	if !errors.Is(err, locked) || len(frames.replies) != 0 {
		t.Fatal("preview returned after session ended")
	}
}

func TestBookmarkPreviewSelectionUsesOnlyTargetAndSelectedRows(t *testing.T) {
	browser := route.Browser{ID: "here", RouteID: "route"}
	sites := []profile.Site{
		{BrowserID: "here", ID: "old", Name: "旧标题", URL: "https://Example.test:443/"},
		{BrowserID: "elsewhere", ID: "foreign", Name: "另一身份", URL: "https://example.test/new"},
	}
	input := []bookmarkhtml.Bookmark{
		{Name: "新标题", URL: "https://example.test"},
		{Name: "资料", URL: "https://example.test/new"},
		{Name: "重复", URL: "https://example.test/new"},
	}
	items := bookmarkPreviews(browser, sites, input, true)
	if len(items) != 3 || !items[0].CanUpdate || !items[0].Duplicate || items[1].Duplicate || items[2].Reason == "" {
		t.Fatalf("incorrect preview: %+v", items)
	}
	rows, err := (bookmarkSelection{Keys: []string{"1"}, UpdateKeys: []string{"0"}}).rows(items)
	if err != nil || len(rows) != 2 || rows[0].ID != "old" || rows[0].Name != "新标题" || rows[1].ID != "" {
		t.Fatalf("unexpected selected rows: %+v, %v", rows, err)
	}
	for _, invalid := range []bookmarkSelection{{Keys: []string{"0"}}, {UpdateKeys: []string{"1"}}, {Keys: []string{"2"}}, {Keys: []string{"missing"}}, {Keys: []string{"1", "1"}}} {
		if _, err := invalid.rows(items); err == nil {
			t.Fatalf("accepted %+v", invalid)
		}
	}
	export := bookmarkPreviews(browser, sites, nil, false)
	if len(export) != 1 || export[0].Key != "old" {
		t.Fatalf("wrong export identity: %+v", export)
	}
	var file bytes.Buffer
	selected, err := (bookmarkSelection{Keys: []string{"old"}}).rows(export)
	if err != nil {
		t.Fatal(err)
	}
	want := []bookmarkhtml.Bookmark{{Name: selected[0].Name, URL: selected[0].URL}}
	if err := bookmarkhtml.Write(&file, want); err != nil {
		t.Fatal(err)
	}
	got, err := bookmarkhtml.Read(&file)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("export round trip: %+v, %v", got, err)
	}
	browser.RouteID = ""
	items = bookmarkPreviews(browser, nil, []bookmarkhtml.Bookmark{{Name: "outside", URL: "https://example.test/"}, {Name: "inside", URL: "http://127.0.0.1:8000/"}}, true)
	if items[0].Reason == "" || items[1].Reason != "" {
		t.Fatal("local-only browser preview did not respect address restrictions")
	}
}
