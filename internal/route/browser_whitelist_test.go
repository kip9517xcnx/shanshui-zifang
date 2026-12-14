package route

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestBrowserDomainWhitelistOff(t *testing.T) {
	cases := []struct {
		name string
		b    Browser
		want bool
	}{
		{"route bound, switch off", Browser{ID: "b1", RouteID: "r1", DisableDomainWhitelist: true}, true},
		{"route bound, switch on", Browser{ID: "b1", RouteID: "r1"}, false},
		{"local only ignores switch", Browser{ID: "b1", DisableDomainWhitelist: true}, false},
		{"local id ignores switch", Browser{ID: LocalBrowserID, RouteID: "r1", DisableDomainWhitelist: true}, false},
	}
	for _, tc := range cases {
		if got := tc.b.DomainWhitelistOff(); got != tc.want {
			t.Errorf("%s: DomainWhitelistOff() = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A profile saved before this field existed must keep the whitelist on, and a
// browser with the default value must not write the key, so older builds that
// ignore it still fail closed to the whitelist.
func TestBrowserDomainWhitelistFieldIsOptional(t *testing.T) {
	var saved Browser
	if err := json.Unmarshal([]byte(`{"id":"b1","name":"A","routeId":"r1"}`), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.DomainWhitelistOff() {
		t.Fatal("browser saved without the key must keep the whitelist on")
	}
	data, err := json.Marshal(Browser{ID: "b1", Name: "A", RouteID: "r1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "disableDomainWhitelist") {
		t.Fatalf("default browser wrote the optional key: %s", data)
	}
}
