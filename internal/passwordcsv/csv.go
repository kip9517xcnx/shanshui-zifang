// Package passwordcsv handles the URL, username and password columns shared by
// Chrome and Firefox password files. Browser identities are selected by the caller.
package passwordcsv

import (
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

const maxBytes = 16 << 20

type Entry struct{ URL, Username, Password string }

// Origin is the identity a form login will use in the target password manager.
func Origin(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.ToLower(u.Host)
	if (u.Scheme == "http" && u.Port() == "80") || (u.Scheme == "https" && u.Port() == "443") {
		host = host[:strings.LastIndexByte(host, ':')]
	}
	return u.Scheme + "://" + host
}

func Read(r io.Reader) ([]Entry, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	defer clear(raw)
	if err != nil {
		return nil, errors.New("读取 CSV 文件失败")
	}
	if len(raw) > maxBytes {
		return nil, errors.New("密码 CSV 超过 16 MiB")
	}
	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, errors.New("请选择 UTF-8 编码的密码 CSV")
	}
	// encoding/csv normalizes CRLF even inside quoted fields. Gecko allows
	// passwords with line breaks; reserve NUL (rejected above) to preserve CR.
	quoted := false
	for i, b := range raw {
		switch b {
		case '"':
			quoted = !quoted
		case '\r':
			if quoted {
				raw[i] = 0
			}
		}
	}
	rd := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})))
	header, err := rd.Read()
	if err != nil {
		return nil, errors.New("无法读取密码 CSV 表头")
	}
	cols := make(map[string]int)
	for i, col := range header {
		col = strings.ToLower(strings.TrimSpace(col))
		if _, ok := cols[col]; ok {
			return nil, errors.New("密码 CSV 的列名重复")
		}
		cols[col] = i
	}
	for _, name := range []string{"url", "username", "password"} {
		if _, ok := cols[name]; !ok {
			return nil, fmt.Errorf("密码 CSV 缺少 %s 列", name)
		}
	}
	var entries []Entry
	for {
		row, err := rd.Read()
		if err == io.EOF {
			return entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("CSV 第 %d 条记录格式不正确", len(entries)+1)
		}
		e := Entry{URL: Origin(row[cols["url"]]), Username: strings.ReplaceAll(row[cols["username"]], "\x00", "\r"), Password: strings.ReplaceAll(row[cols["password"]], "\x00", "\r")}
		if e.URL == "" || e.Password == "" {
			return nil, fmt.Errorf("CSV 第 %d 条记录缺少有效的网页地址或密码", len(entries)+1)
		}
		if len(e.URL)+len(e.Username)+len(e.Password) > 64<<10 {
			return nil, fmt.Errorf("CSV 第 %d 条记录过长", len(entries)+1)
		}
		if len(entries) >= 50000 {
			return nil, errors.New("单个文件最多支持 50,000 条网页密码")
		}
		if idx, ok := cols["httprealm"]; ok && row[idx] != "" {
			return nil, fmt.Errorf("CSV 第 %d 条是 HTTP 认证记录，目前仅支持网页表单密码", len(entries)+1)
		}
		entries = append(entries, e)
	}
}

func Write(w io.Writer, entries []Entry) error {
	c := csv.NewWriter(w)
	if err := c.Write([]string{"url", "username", "password"}); err != nil {
		return err
	}
	for _, e := range entries {
		if err := c.Write([]string{e.URL, e.Username, e.Password}); err != nil {
			return err
		}
	}
	c.Flush()
	return c.Error()
}
