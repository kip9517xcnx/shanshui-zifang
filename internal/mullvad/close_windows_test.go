//go:build windows

package mullvad

import (
	"context"
	"testing"

	"golang.org/x/sys/windows"
)

// Two initially unsignalled handles stand in for browser processes. Both exit
// requests must already have been issued on the very first message-pump turn.
func TestCloseSessionsSharesOneGracePeriod(t *testing.T) {
	sessions := make([]*Session, 2)
	finished := 0
	for i := range sessions {
		h, err := windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		sessions[i] = &Session{ctx: ctx, cancel: func() { finished++; cancel() }, native: &nativeSession{process: h}}
	}
	frames := 0
	CloseSessions([]*Session{sessions[0], nil, sessions[1], sessions[0]}, func() {
		frames++
		for _, s := range sessions {
			if !s.closed {
				t.Error("waited for one kernel before requesting another to quit")
			}
			if err := windows.SetEvent(s.native.process); err != nil {
				t.Error(err)
			}
		}
	})
	for _, s := range sessions {
		s.Close()
		if s.Alive() || s.native.process != 0 {
			t.Error("kernel not released")
		}
	}
	if frames == 0 || finished != 2 {
		t.Fatalf("message pump turns=%d, cleanup calls=%d", frames, finished)
	}
}
