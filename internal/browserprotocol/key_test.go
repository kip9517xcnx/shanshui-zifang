package browserprotocol

import "testing"

func TestPageKey(t *testing.T) {
	if got := PageKey("内部系统", ""); got != "内部系统" {
		t.Fatalf("legacy page key = %q", got)
	}
	a := PageKey("内部系统", "tunnel-a")
	b := PageKey("内部系统", "tunnel-b")
	if a == b {
		t.Fatalf("same site name across tunnels collided: %q", a)
	}
	if got := PageKey("内部系统", "tunnel-a"); got != a {
		t.Fatalf("page key is not deterministic: %q vs %q", got, a)
	}
}
