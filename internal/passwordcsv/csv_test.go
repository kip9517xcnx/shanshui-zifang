package passwordcsv

import (
	"bytes"
	"slices"
	"strings"
	"testing"
)

func TestChromeFirefoxAndQuotedRoundTrip(t *testing.T) {
	src := "\ufeff" + `name,url,username,password,note
Test,https://EXAMPLE.test:443/login,测试账号,"comma,""quote""
line",x
`
	entries, err := Read(strings.NewReader(src))
	want := []Entry{{URL: "https://example.test", Username: "测试账号", Password: `comma,"quote"
line`}}
	if err != nil || !slices.Equal(entries, want) {
		t.Fatal("Chrome import", err)
	}
	var out bytes.Buffer
	if err = Write(&out, entries); err != nil {
		t.Fatal(err)
	}
	again, err := Read(&out)
	if err != nil || !slices.Equal(entries, again) {
		t.Fatal("round trip", err)
	}
	entries, err = Read(strings.NewReader(`url,username,password,httpRealm,formActionOrigin,guid,timeCreated
http://[::1]:80/, , x ,,http://[::1],abcd,0
`))
	if err != nil || len(entries) != 1 || entries[0] != (Entry{URL: "http://[::1]", Username: " ", Password: " x "}) {
		t.Fatal("Firefox import", err)
	}
}

func TestInvalidCSVNeverReturnsPartialEntriesOrSecrets(t *testing.T) {
	for _, src := range []string{`username,password
x,y
`, `url,password,password,username
`, `url,username,password
file:///x,u,secret-value
`, `url,username,password
https://ok.invalid,u,good
https://bad.invalid,u,"secret-value
`, `url,username,password,httpRealm
https://example.test,u,secret-value,realm
`} {
		rows, err := Read(strings.NewReader(src))
		if rows != nil || err == nil || strings.Contains(err.Error(), "secret-value") {
			t.Fatal("invalid file accepted or exposed values")
		}
	}
}

func TestQuotedCRLFAndLoneCarriageReturnSurviveRoundTrip(t *testing.T) {
	cr := string(byte(13))
	lf := string(byte(10))
	const site = "https://fixture.invalid"
	want := []Entry{{URL: site, Username: "u" + cr + lf + "n", Password: "a" + cr + lf + "b" + cr + "c" + lf + "d"}}
	var out bytes.Buffer
	if err := Write(&out, want); err != nil {
		t.Fatal(err)
	}
	got, err := Read(&out)
	if err != nil || !slices.Equal(want, got) {
		t.Fatal("embedded password line endings changed", err)
	}
}
