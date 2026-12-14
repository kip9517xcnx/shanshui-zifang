package browserpolicy

import "testing"

func TestIsLocalTarget(t *testing.T) {
	local := []string{
		"", "localhost", "api.localhost", "127.0.0.1", "127.1", "2130706433", "0x7f000001",
		"::1", "[::1]", "0.0.0.0", "::", "169.254.169.254", "fe80::1%eth0",
	}
	for _, host := range local {
		if !IsLocalTarget(host) {
			t.Errorf("IsLocalTarget(%q) = false, want true", host)
		}
	}
	external := []string{"example.com", "baidu.com", "xn--fiqs8s.com", "3com.com", "8.8.8.8", "10.0.0.5"}
	for _, host := range external {
		if IsLocalTarget(host) {
			t.Errorf("IsLocalTarget(%q) = true, want false", host)
		}
	}
}
