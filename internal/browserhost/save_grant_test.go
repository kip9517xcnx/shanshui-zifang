//go:build windows

package browserhost

import (
	"testing"
	"time"
)

func TestSaveGrantAllowsOnlyRightClickedURIOnce(t *testing.T) {
	now := time.Unix(1000, 0)
	var g saveGrant
	if g.consume("https://a.example/x.png", now) {
		t.Fatal("download without gesture must stay blocked")
	}
	g.grantURIs(now, "https://a.example/x.png", "")
	if g.consume("https://a.example/other.zip", now) {
		t.Fatal("unrelated download must stay blocked")
	}
	if !g.consume("https://a.example/x.png#frag", now.Add(time.Second)) {
		t.Fatal("right-clicked image download should be allowed")
	}
	if g.consume("https://a.example/x.png", now.Add(2*time.Second)) {
		t.Fatal("grant must be single-use")
	}
}

func TestSaveGrantExpires(t *testing.T) {
	now := time.Unix(1000, 0)
	var g saveGrant
	g.grantURIs(now, "https://a.example/x.png")
	if g.consume("https://a.example/x.png", now.Add(saveGrantWindow+time.Second)) {
		t.Fatal("expired grant must not allow download")
	}
	g.grantPageSave(now)
	if g.consume("https://a.example/page.html", now.Add(saveGrantWindow+time.Second)) {
		t.Fatal("expired page-save grant must not allow download")
	}
}

func TestSaveGrantPageSaveAllowsNextDownload(t *testing.T) {
	now := time.Unix(1000, 0)
	var g saveGrant
	g.grantPageSave(now)
	if !g.consume("https://a.example/page.html", now.Add(time.Second)) {
		t.Fatal("page Save As should allow the following download")
	}
	if g.consume("https://a.example/page.html", now.Add(2*time.Second)) {
		t.Fatal("page-save grant must be single-use")
	}
}
