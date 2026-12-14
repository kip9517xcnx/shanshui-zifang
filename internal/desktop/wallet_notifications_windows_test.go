//go:build windows

package desktop

import (
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/shanshuiapi/shanshui-zifang/internal/wallet"
	"github.com/wailsapp/wails/v3/pkg/w32"
)

func TestWalletNativeNotification(t *testing.T) {
	n := wallet.ScanNotice{Wallet: "private-wallet", WalletName: "经营钱包", AccountName: "店铺收款", Number: 7, Network: "tron", Hash: "private-hash", Asset: "contract-address", Symbol: "USDT", Chain: "波场 TRON", Direction: "到账", Count: 1, Event: "4"}
	tr := &nativeTray{walletBalloon: &n}
	data := walletBalloonData(tr, n)
	title := strings.TrimRight(string(utf16.Decode(data.SzInfoTitle[:])), "\x00")
	text := strings.TrimRight(string(utf16.Decode(data.SzInfo[:])), "\x00")
	if title != "经营钱包 · 店铺收款" || text != "波场 TRON · USDT 到账" || data.UFlags != w32.NIF_INFO || data.DwInfoFlags&w32.NIIF_RESPECT_QUIET_TIME == 0 {
		t.Fatal("unexpected desktop payload", text)
	}
	got, ok := tr.takeWalletBalloon()
	if !ok || got != n {
		t.Fatal("wrong click target")
	}
	if _, ok = tr.takeWalletBalloon(); ok {
		t.Fatal("duplicate click")
	}
	n.Count = 4
	if walletActivityText(n) != "波场 TRON · 有 4 条新的资产活动" {
		t.Fatal("grouped notification")
	}
}

func TestLongWalletBalloonTitlesKeepBothNames(t *testing.T) {
	for _, tc := range []struct{ wallet, account, want string }{
		{strings.Repeat("商", 60), "账户 2", strings.Repeat("商", 55) + "… · 账户 2"},
		{"日常", strings.Repeat("账", 60), "日常 · " + strings.Repeat("账", 57) + "…"},
		{strings.Repeat("🪙", 60), strings.Repeat("账", 60), strings.Repeat("🪙", 14) + "… · " + strings.Repeat("账", 29) + "…"},
	} {
		n := wallet.ScanNotice{WalletName: tc.wallet, AccountName: tc.account}
		data := walletBalloonData(&nativeTray{}, n)
		got := strings.TrimRight(string(utf16.Decode(data.SzInfoTitle[:])), "\x00")
		if got != tc.want || data.SzInfoTitle[len(data.SzInfoTitle)-1] != 0 {
			t.Errorf("desktop title = %q, want %q", got, tc.want)
		}
	}
}

func TestPendingWalletActivityReturnsToMainWindow(t *testing.T) {
	first := wallet.ScanNotice{Hash: "already showing"}
	second := wallet.ScanNotice{Hash: "next desktop banner"}
	third := wallet.ScanNotice{Hash: "waiting when the user opens the window"}
	tray := nativeTray{walletBalloon: &first, walletQueue: []wallet.ScanNotice{second, third}}
	showDesktop := func(n wallet.ScanNotice) { tray.walletBalloon = &n }
	tray.deliverPendingWalletActivity(showDesktop)
	if expired, ok := tray.takeWalletBalloon(); !ok || expired != first {
		t.Fatal("next activity replaced the displayed banner")
	}
	tray.deliverPendingWalletActivity(showDesktop)
	if clicked, ok := tray.takeWalletBalloon(); !ok || clicked != second {
		t.Fatal("wrong activity for desktop click")
	}
	var window []wallet.ScanNotice
	showInWindow := func(n wallet.ScanNotice) { window = append(window, n) }
	tray.deliverPendingWalletActivity(showInWindow)
	tray.deliverPendingWalletActivity(showInWindow)
	if len(window) != 1 || window[0] != third || tray.walletBalloon != nil {
		t.Fatalf("unexpected window deliveries: %+v", window)
	}
}
