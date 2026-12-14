//go:build windows

package desktop

import (
	"encoding/json"
	"fmt"
	"unicode/utf16"

	"github.com/shanshuiapi/shanshui-zifang/internal/wallet"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

// Window-targeted delivery keeps account metadata out of the application's
// broadcast event bus. The renderer still has to unlock through its private stream.
func (d *desktopApp) walletEvent(action string, n wallet.ScanNotice) {
	if d.mainWindow == nil {
		return
	}
	raw, err := json.Marshal(struct {
		Action string
		wallet.ScanNotice
	}{action, n})
	if err == nil {
		d.mainWindow.ExecJS("window.dispatchEvent(new CustomEvent('shanshui-wallet-notice',{detail:" + string(raw) + "}))")
	}
}

// Windows limits the title in UTF-16 units. Give short names their full length
// and share the remaining space so the account stays recognizable.
func walletBalloonTitle(n wallet.ScanNotice, limit int) string {
	w, a := utf16.Encode([]rune(n.WalletName)), utf16.Encode([]rune(n.AccountName))
	room := limit - 3 // the separator occupies three UTF-16 units
	wMax := min(len(w), max(room/2, room-len(a)))
	short := func(units []uint16, size int) string {
		if len(units) <= size {
			return string(utf16.Decode(units))
		}
		end := size - 1 // reserve one unit for the ellipsis
		if end > 0 && units[end-1] >= 0xd800 && units[end-1] <= 0xdbff {
			end--
		}
		return string(utf16.Decode(units[:end])) + "…"
	}
	return short(w, wMax) + " · " + short(a, room-wMax)
}

func walletActivityText(n wallet.ScanNotice) string {
	if n.Count > 1 {
		return fmt.Sprintf("%s · 有 %d 条新的资产活动", n.Chain, n.Count)
	}
	return n.Chain + " · " + n.Symbol + " " + n.Direction
}
func (d *desktopApp) walletNotice(n wallet.ScanNotice) {
	application.InvokeAsync(func() {
		if d.mainWindow == nil {
			return
		}
		if n.RefreshState != "" {
			d.walletEvent("refresh", n)
			return
		}
		d.presentWalletActivity(n)
	})
}
func walletBalloonData(t *nativeTray, n wallet.ScanNotice) w32.NOTIFYICONDATA {
	nid := t.notifyData()
	nid.UFlags = w32.NIF_INFO
	nid.DwInfoFlags = w32.NIIF_INFO | w32.NIIF_RESPECT_QUIET_TIME
	copy(nid.SzInfoTitle[:len(nid.SzInfoTitle)-1], utf16.Encode([]rune(walletBalloonTitle(n, len(nid.SzInfoTitle)-1))))
	copy(nid.SzInfo[:len(nid.SzInfo)-1], utf16.Encode([]rune(walletActivityText(n))))
	return nid
}
func (d *desktopApp) showWalletActivity(n wallet.ScanNotice) {
	n.Message = walletActivityText(n)
	d.walletEvent("activity", n)
}

func (d *desktopApp) presentWalletActivity(n wallet.ScanNotice) {
	t := d.tray
	if t != nil && t.available && (d.mainWindow.IsMinimised() ||
		w32.GetForegroundWindow() != w32.HWND(uintptr(d.mainWindow.NativeWindow()))) {
		if t.walletBalloon != nil {
			t.walletQueue = append(t.walletQueue, n)
			return
		}
		nid := walletBalloonData(t, n)
		if w32.ShellNotifyIcon(w32.NIM_MODIFY, &nid) {
			t.walletBalloon = &n
			return
		}
	}
	d.showWalletActivity(n)
}

func (d *desktopApp) finishWalletBalloon(open bool) {
	t := d.tray
	n, ok := t.takeWalletBalloon()
	if !ok {
		return
	}
	present := d.presentWalletActivity
	if open {
		d.showMain()
		d.walletEvent("open", n)
		// Windows may still be transferring focus to the window we just opened.
		present = d.showWalletActivity
	}
	t.deliverPendingWalletActivity(present)
}

func (t *nativeTray) deliverPendingWalletActivity(present func(wallet.ScanNotice)) {
	for t.walletBalloon == nil && len(t.walletQueue) > 0 {
		n := t.walletQueue[0]
		t.walletQueue = t.walletQueue[1:]
		present(n)
	}
}

func (t *nativeTray) takeWalletBalloon() (wallet.ScanNotice, bool) {
	if t == nil || t.walletBalloon == nil {
		return wallet.ScanNotice{}, false
	}
	n := *t.walletBalloon
	t.walletBalloon = nil
	return n, true
}
