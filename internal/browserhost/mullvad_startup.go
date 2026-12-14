//go:build windows

package browserhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

var startMullvad = mullvad.Start

type mullvadLaunch struct {
	key     string
	cancel  context.CancelFunc
	done    chan struct{}
	session *mullvad.Session
	err     error
}

func mullvadProfileKey(site string, keepLogin bool) string {
	if keepLogin {
		return "persistent"
	}
	sum := sha256.Sum256([]byte(site))
	return "ephemeral-" + hex.EncodeToString(sum[:8])
}

func (w *TunnelWindow) launchMullvad(key string, keepLogin bool) *mullvadLaunch {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	launch := &mullvadLaunch{key: key, cancel: cancel, done: make(chan struct{})}
	options := mullvad.Options{
		TimeZone:   w.timeZone,
		Shortcuts:  mullvadShortcutBindings(),
		Executable: w.host.mullvadExecutable,
		ProfileDir: filepath.Join(w.host.mullvadDataDir, key),
		ProxyAddr:  w.host.mullvadProxyAddr,
		KeepLogin:  keepLogin,
		Parent:     w.window.hwnd,
	}
	go func() {
		defer close(launch.done)
		defer cancel()
		launch.session, launch.err = startMullvad(ctx, options)
	}()
	return launch
}

// Prepare a blank Gecko session. The normal tab flow still waits for the
// route and session-restore choice before it can navigate any website.
func (w *TunnelWindow) prepareMullvadStartup(site string, keepLogin bool) {
	site = strings.TrimSpace(site)
	if !w.starting || w.host.mullvadExecutable == "" || w.mullvadStartup != nil {
		return
	}
	if site == "" {
		// The browser was opened without choosing a site. Overlap the handshake
		// with a blank kernel only if every preset uses the same persistent profile.
		if len(w.home.Bookmarks) == 0 {
			return
		}
		for _, link := range w.home.Bookmarks {
			if link.Site == nil || !link.Site.KeepLogin {
				return
			}
		}
		keepLogin = true
	}
	key := mullvadProfileKey(site, keepLogin)
	if w.host.mullvadSessions[key] == nil {
		w.mullvadStartup = w.launchMullvad(key, keepLogin)
	}
}

func (w *TunnelWindow) takeMullvadStartup(key string, keepLogin bool) *mullvadLaunch {
	if launch := w.mullvadStartup; launch != nil && launch.key == key {
		w.mullvadStartup = nil
		return launch
	}
	return w.launchMullvad(key, keepLogin)
}

// A tab can be inside launch.wait when WM_CLOSE arrives via its message pump.
// Cancel both prewarm and claimed launches, and retain their results until teardown finishes.
func (w *TunnelWindow) closeWindowKernels() {
	var launches []*mullvadLaunch
	stop := func(l *mullvadLaunch) {
		if l != nil {
			l.cancel()
			launches = append(launches, l)
		}
	}
	stop(w.mullvadStartup)
	w.mullvadStartup = nil
	for _, tab := range w.tabs {
		if p := tab.page; p != nil {
			stop(p.launch)
			p.launch = nil
		}
	}
	sessions := w.host.takeWindowSessions(w.id)
	for _, l := range launches {
		l.join()
		if l.session != nil {
			sessions = append(sessions, l.session)
		}
	}
	mullvad.CloseSessions(sessions, pumpClosingMessages)
}

func (launch *mullvadLaunch) join() {
	for {
		select {
		case <-launch.done:
			return
		default:
			if !pumpOnce() {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
}

func (launch *mullvadLaunch) wait(w *TunnelWindow) (*mullvad.Session, error) {
	launch.join()
	if w.closed {
		// A tab removed just before the window closed may no longer be in the batch.
		mullvad.CloseSessions([]*mullvad.Session{launch.session}, pumpClosingMessages)
		return nil, fmt.Errorf("浏览器窗口已关闭")
	}
	return launch.session, launch.err
}
