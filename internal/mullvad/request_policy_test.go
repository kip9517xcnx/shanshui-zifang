package mullvad

import (
	"encoding/json"
	"testing"
)

func TestRequestPolicyMessagesUseTheBrowserContext(t *testing.T) {
	const payload = `{"context":"tab-a","document":false,"request":{"request":"1","url":"https://example.test/asset.js","method":"GET"}}`
	for _, tc := range []struct {
		name, channel, source, kind string
		keep, policy                bool
	}{
		{"browser policy", requestPolicyChannel, "browser-chrome", "string", true, true},
		{"page is not the policy authority", requestPolicyChannel, "tab-a", "string", false, false},
		{"missing sender", requestPolicyChannel, "", "string", false, false},
		{"unexpected payload type", requestPolicyChannel, "browser-chrome", "object", false, false},
		{"normal page message", "shanshui", "tab-a", "string", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, e := json.Marshal(map[string]any{"channel": tc.channel, "source": map[string]string{"context": tc.source}, "data": map[string]string{"type": tc.kind, "value": payload}})
			if e != nil {
				t.Fatal(e)
			}
			original := Event{Method: "script.message", Params: data}
			event, ok := original.decodePolicyMessage("browser-chrome")
			if ok != tc.keep || (event.Method == RequestPolicyEvent) != tc.policy {
				t.Fatalf("kept=%t method=%q", ok, event.Method)
			}
			if tc.policy && (string(event.Params) != payload || !event.needsRequestPump()) {
				t.Fatal("request decision was not queued for immediate processing")
			}
			if ok && !tc.policy && (event.Method != original.Method || string(event.Params) != string(original.Params)) {
				t.Fatal("ordinary page message changed")
			}
		})
	}
}
