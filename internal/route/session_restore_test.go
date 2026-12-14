package route

import "testing"

func TestBrowserSessionRestoreModeDefaultsToAsk(t *testing.T) {
	if got := (Browser{}).EffectiveSessionRestoreMode(); got != SessionRestoreAsk {
		t.Fatalf("legacy browser mode = %q, want ask", got)
	}
	if got := NormalizeSessionRestoreMode("unexpected"); got != SessionRestoreAsk {
		t.Fatalf("unknown browser mode = %q, want ask", got)
	}
}
