package route

import (
	"encoding/json"
	"strings"
	"testing"
)

// A server saved before the auto-connect field existed keeps the default, and
// a server on the default must not write the key, so old builds ignore it and
// still work.
func TestServerAutoConnectDefaultsOn(t *testing.T) {
	var saved Server
	if err := json.Unmarshal([]byte(`{"id":"s1","name":"A","host":"h","port":22,"user":"u","authType":"password"}`), &saved); err != nil {
		t.Fatal(err)
	}
	if !saved.AutoConnectEnabled() {
		t.Fatal("server saved without the key must auto-connect")
	}
	disabled := false
	if (Server{ID: "s1", AutoConnect: &disabled}).AutoConnectEnabled() {
		t.Fatal("explicit false must disable auto-connect")
	}
	data, err := json.Marshal(Server{ID: "s1", Name: "A", Host: "h", Port: 22, User: "u", AuthType: AuthPassword})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "autoConnect") {
		t.Fatalf("default server wrote the optional key: %s", data)
	}
}
