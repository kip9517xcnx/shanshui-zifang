//go:build windows

package browserhost

import "testing"

// Regression for the frozen save-password bubble / Save As dialog: the
// browser window must never veto deactivation, otherwise WebView2's owned
// popups are drawn but cannot take clicks.
func TestNCActivateNeverVetoesDeactivation(t *testing.T) {
	w := &TunnelWindow{focused: true}
	if got := w.handleNCActivate(0); got == 0 {
		t.Fatal("WM_NCACTIVATE(FALSE) must return TRUE to allow deactivation")
	}
	if w.focused {
		t.Fatal("focus state should follow deactivation")
	}
	if got := w.handleNCActivate(1); got == 0 {
		t.Fatal("WM_NCACTIVATE(TRUE) must return TRUE")
	}
	if !w.focused {
		t.Fatal("focus state should follow activation")
	}
}
