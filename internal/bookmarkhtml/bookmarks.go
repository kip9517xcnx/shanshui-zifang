// Package bookmarkhtml reads and writes the Netscape bookmark format used by browsers.
package bookmarkhtml

import (
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"net/url"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	MaxFileBytes = 32 << 20
	MaxBookmarks = 20000
)

var errTooLarge = errors.New("书签文件超过 32 MiB")
var errTooMany = errors.New("书签数量超过 20000 条")

type Bookmark struct {
	Name string
	URL  string
}

func webBookmark(name, address string) (Bookmark, bool) {
	address = strings.TrimSpace(address)
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return Bookmark{}, false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = u.Hostname()
	}
	return Bookmark{Name: name, URL: address}, true
}

// Read flattens folders in document order. Non-web bookmarks are skipped.
// Equal URLs are kept so the caller can apply the target browser's merge policy.
func Read(r io.Reader) ([]Bookmark, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > MaxFileBytes {
		return nil, errTooLarge
	}
	decoded, err := charset.NewReader(bytes.NewReader(raw), "")
	if err != nil {
		return nil, fmt.Errorf("无法读取书签文件：%w", err)
	}
	z := xhtml.NewTokenizer(decoded)
	var bookmarks []Bookmark
	var href string
	var title strings.Builder
	var sawList bool
	depth := 0
	finish := func() error {
		if href != "" {
			if item, ok := webBookmark(title.String(), href); ok {
				if len(bookmarks) >= MaxBookmarks {
					return errTooMany
				}
				bookmarks = append(bookmarks, item)
			}
		}
		href = ""
		title.Reset()
		return nil
	}
	for {
		kind := z.Next()
		switch kind {
		case xhtml.ErrorToken:
			if err := z.Err(); err != io.EOF {
				return nil, err
			}
			if !sawList {
				return nil, errors.New("文件中缺少 HTML 书签列表")
			}
			if err := finish(); err != nil {
				return nil, err
			}
			return bookmarks, nil
		case xhtml.TextToken:
			if href != "" {
				title.Write(z.Text())
			}
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken, xhtml.EndTagToken:
			tag, more := z.TagName()
			switch string(tag) {
			case "a", "dt", "dd", "dl", "h3":
				// Browser exports often omit closing DT and P tags.
				if err := finish(); err != nil {
					return nil, err
				}
			default:
				continue
			}
			switch string(tag) {
			case "dl":
				if kind == xhtml.StartTagToken {
					depth++
					sawList = true
				} else if kind == xhtml.EndTagToken && depth > 0 {
					depth--
				}
			case "a":
				if depth == 0 || kind == xhtml.EndTagToken {
					continue
				}
				for more {
					var key, value []byte
					key, value, more = z.TagAttr()
					if string(key) == "href" {
						href = string(value)
						break
					}
				}
			}
		}
	}
}

// Write emits UTF-8 HTML. It validates and escapes every item before writing.
func Write(w io.Writer, bookmarks []Bookmark) error {
	if len(bookmarks) > MaxBookmarks {
		return errTooMany
	}
	const footer = "</DL><p>\n"
	var out strings.Builder
	out.WriteString("<!DOCTYPE NETSCAPE-Bookmark-file-1>\n<META HTTP-EQUIV=\"Content-Type\" CONTENT=\"text/html; charset=UTF-8\">\n<TITLE>Bookmarks</TITLE>\n<H1>Bookmarks</H1>\n<DL><p>\n")
	for i, item := range bookmarks {
		b, ok := webBookmark(item.Name, item.URL)
		if !ok {
			return fmt.Errorf("第 %d 个书签的地址无效", i+1)
		}
		fmt.Fprintf(&out, "    <DT><A HREF=\"%s\">%s</A>\n", html.EscapeString(b.URL), html.EscapeString(b.Name))
		if out.Len()+len(footer) > MaxFileBytes {
			return errTooLarge
		}
	}
	out.WriteString(footer)
	_, err := io.WriteString(w, out.String())
	return err
}
