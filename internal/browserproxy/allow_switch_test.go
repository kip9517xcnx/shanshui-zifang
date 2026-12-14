package browserproxy

import "testing"

func TestAllowListDomainSwitch(t *testing.T) {
	list := NewAllowList(false)
	if list.Allows("example.test") {
		t.Fatal("whitelist-only list allowed an unlisted host")
	}
	list.SetAllowAll(true)
	if !list.Allows("example.test") {
		t.Fatal("switch off should allow an external host")
	}
	for _, host := range []string{"127.0.0.1", "localhost", "169.254.169.254"} {
		if list.Allows(host) {
			t.Fatalf("switch off must still block local target %q", host)
		}
	}
	list.SetAllowAll(false)
	if list.Allows("example.test") {
		t.Fatal("switch back on should restore the whitelist")
	}
	list.SetHosts([]string{"localhost", "169.254.169.254"})
	for _, host := range []string{"localhost", "service.localhost", "169.254.169.254"} {
		list.AllowOnce(host)
		if list.Allows(host) {
			t.Fatalf("routed proxy accepted a protected local target %q", host)
		}
	}
}
