package bookmarkhtml

import (
	"bytes"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
)

func TestBrowserExport(t *testing.T) {
	const fixture = `<!DOCTYPE NETSCAPE-Bookmark-file-1>
<META HTTP-EQUIV="Content-Type" CONTENT="text/html; charset=UTF-8">
<TITLE>Bookmarks</TITLE><H1>Bookmarks</H1>
<a href="https://outside.test">Not a bookmark</a>
<DL><p>
  <DT><H3 ADD_DATE="123" PERSONAL_TOOLBAR_FOLDER="true">Bookmarks Bar</H3>
  <DL><p>
    <DT><A ADD_DATE="123" HREF="https://example.test/a?x=1&amp;y=2#tab">项目 &amp; <b>文档</b></A>
    <DD>description only
    <DT><A HREF="javascript:alert(1)">Bookmarklet</A>
    <DT><A HREF="about:blank">Internal</A>
    <DT><A HREF="file:///C:/test">Local file</A>
    <DT><A HREF="/not-a-bookmark">Relative</A>
    <DT><A HREF="https://">Invalid</A>
    <DT><A HREF="https://example.test/a?x=1&amp;y=2#tab">Alternate title</A>
  </DL><p>
  <DT><A HREF="http://127.0.0.1:8080/local"></A>
</DL><p>`
	want := []Bookmark{
		{Name: "项目 & 文档", URL: "https://example.test/a?x=1&y=2#tab"},
		{Name: "Alternate title", URL: "https://example.test/a?x=1&y=2#tab"},
		{Name: "127.0.0.1", URL: "http://127.0.0.1:8080/local"},
	}
	got, err := Read(strings.NewReader(fixture))
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("Read = %#v, %v", got, err)
	}
}

func TestRoundTripEscapes(t *testing.T) {
	original := []Bookmark{{Name: "德文 ä / 中文 / <title> & \"quoted\" 'single'", URL: "https://example.test/pay?a=1&b=2#frag"}}
	var file bytes.Buffer
	if err := Write(&file, original); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(file.String(), "<title>") || !strings.Contains(file.String(), "a=1&amp;b=2#frag") || !strings.HasPrefix(file.String(), "<!DOCTYPE NETSCAPE-Bookmark-file-1>") {
		t.Fatalf("unexpected HTML: %q", file.String())
	}
	got, err := Read(&file)
	if err != nil || !slices.Equal(got, original) {
		t.Fatalf("round trip = %#v, %v", got, err)
	}
}

func TestLegacyCharset(t *testing.T) {
	raw := "<meta charset=windows-1252><dl><dt><a href='https://example.test'>Caf\xe9</a></dl>"
	got, err := Read(strings.NewReader(raw))
	if err != nil || len(got) != 1 || got[0].Name != "Café" {
		t.Fatalf("Read = %#v, %v", got, err)
	}
}

func TestInvalidAndEmpty(t *testing.T) {
	if _, err := Read(strings.NewReader("<html><a href='https://example.test'>title</a></html>")); err == nil {
		t.Fatal("unrelated document was accepted")
	}
	if got, err := Read(strings.NewReader("<DL><p></DL><p>")); err != nil || len(got) != 0 {
		t.Fatalf("empty list = %v, %v", got, err)
	}
	var out bytes.Buffer
	if err := Write(&out, []Bookmark{{Name: "ok", URL: "https://example.test"}, {Name: "bad", URL: "about:blank"}}); err == nil || out.Len() != 0 {
		t.Fatalf("invalid export = %v, %d bytes", err, out.Len())
	}
}

func TestLimitsAndIOErrors(t *testing.T) {
	overflow := "<dl>" + strings.Repeat("<dt><a href='https://example.test'>name</a>", MaxBookmarks+1) + "</dl>"
	if _, err := Read(strings.NewReader(overflow)); !errors.Is(err, errTooMany) {
		t.Fatalf("record bound = %v", err)
	}
	if _, err := Read(io.LimitReader(zeroReader{}, MaxFileBytes+1)); !errors.Is(err, errTooLarge) {
		t.Fatalf("byte bound = %v", err)
	}
	if err := Write(failingWriter{}, nil); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("write error = %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
