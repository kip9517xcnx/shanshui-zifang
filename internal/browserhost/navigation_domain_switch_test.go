//go:build windows

package browserhost

import "testing"

func TestNavigationPolicyDomainSwitch(t *testing.T) {
	policy, err := NewNavigationPolicy("https://example.test/start")
	if err != nil {
		t.Fatal(err)
	}
	if policy.hostAllowed("other.test") {
		t.Fatal("whitelist-only page allowed an unlisted host")
	}
	policy.SetAllowAll(true)
	if !policy.AllowAll() || !policy.hostAllowed("other.test") {
		t.Fatal("switch off should allow an external host")
	}
	for _, host := range []string{"127.0.0.1", "localhost", "169.254.169.254"} {
		if policy.hostAllowed(host) {
			t.Fatalf("switch off must still block local target %q", host)
		}
	}
	policy.SetAllowAll(false)
	if policy.hostAllowed("other.test") {
		t.Fatal("switch back on should restore the whitelist")
	}
}
