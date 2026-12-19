//go:build windows

package desktop

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"log"
	"sort"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/wallet"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/w32"
	"golang.org/x/sys/windows"
)

const (
	wmTrayMessage = w32.WM_APP + 1
	wmTrayUpdate  = w32.WM_APP + 2
	trayUID       = 1
	trayClassName = "ShanShuiTrayWindow"
)

type nativeTray struct {
	walletBalloon *wallet.ScanNotice
	walletQueue   []wallet.ScanNotice
	hwnd          w32.HWND
	icon          w32.HICON
	status        string
	tooltip       string
	available     bool
}

var (
	sessionNotifications = windows.NewLazySystemDLL("wtsapi32.dll")
	trayApp              *desktopApp
	taskbarCreatedMsg    uint32
	trayCommandSerial    uint32
)

func (d *desktopApp) startTray() {
	application.InvokeSync(func() { d.startTrayOnMain() })
}

func (d *desktopApp) startTrayOnMain() {
	d.trayMu.Lock()
	if d.tray != nil {
		d.trayMu.Unlock()
		return
	}
	trayApp = d
	hInstance := w32.GetModuleHandle("")
	className := w32.MustStringToUTF16Ptr(trayClassName)
	wc := w32.WNDCLASSEX{
		Size:      uint32(unsafe.Sizeof(w32.WNDCLASSEX{})),
		WndProc:   windows.NewCallback(trayWndProc),
		Instance:  hInstance,
		ClassName: className,
	}
	w32.RegisterClassEx(&wc)
	hwnd := w32.CreateWindowEx(0, className, nil, 0, 0, 0, 0, 0, 0, 0, hInstance, unsafe.Pointer(nil))
	if hwnd == 0 {
		d.trayMu.Unlock()
		log.Printf("tray window creation failed: %v", windows.GetLastError())
		return
	}
	if ok, _, err := sessionNotifications.NewProc("WTSRegisterSessionNotification").Call(uintptr(hwnd), 0); ok == 0 {
		log.Printf("wallet lock notifications unavailable: %v", err)
	}
	tray := &nativeTray{hwnd: hwnd}
	d.tray = tray
	d.trayMu.Unlock()

	taskbarCreatedMsg = w32.RegisterWindowMessage(w32.MustStringToUTF16Ptr("TaskbarCreated"))
	d.applyTrayState()
	log.Printf("tray started pid=%d hwnd=%x", windows.GetCurrentProcessId(), hwnd)
}

func (d *desktopApp) stopTray() {
	application.InvokeSync(func() { d.stopTrayOnMain() })
}

func (d *desktopApp) stopTrayOnMain() {
	d.trayMu.Lock()
	tray := d.tray
	d.tray = nil
	d.trayMu.Unlock()
	if tray == nil {
		return
	}
	nid := tray.notifyData()
	if !w32.ShellNotifyIcon(w32.NIM_DELETE, &nid) {
		log.Printf("tray delete failed")
	}
	if tray.icon != 0 {
		w32.DestroyIcon(tray.icon)
	}
	sessionNotifications.NewProc("WTSUnRegisterSessionNotification").Call(uintptr(tray.hwnd))
	w32.DestroyWindow(tray.hwnd)
	trayApp = nil
}

func (d *desktopApp) refreshTray() {
	d.trayMu.Lock()
	tray := d.tray
	d.trayMu.Unlock()
	if tray == nil {
		return
	}
	w32.PostMessage(tray.hwnd, wmTrayUpdate, 0, 0)
}

func (t *nativeTray) notifyData() w32.NOTIFYICONDATA {
	return w32.NOTIFYICONDATA{
		CbSize:           uint32(unsafe.Sizeof(w32.NOTIFYICONDATA{})),
		HWnd:             t.hwnd,
		UID:              trayUID,
		UCallbackMessage: wmTrayMessage,
	}
}

func (d *desktopApp) applyTrayState() {
	d.trayMu.Lock()
	tray := d.tray
	d.trayMu.Unlock()
	if tray == nil {
		return
	}
	views := d.trayBrowsers()
	status := trayStatusFor(views)
	tooltip := tooltipForViews(views)
	if tray.icon == 0 || tray.status != status {
		icon, err := w32.CreateSmallHIconFromImage(trayIconWithStatus(d.trayIcon, status))
		if err != nil {
			log.Printf("tray icon create: %v", err)
		} else {
			old := tray.icon
			tray.icon = icon
			tray.status = status
			log.Printf("tray icon created status=%s handle=%x", status, icon)
			if old != 0 {
				w32.DestroyIcon(old)
			}
		}
	}
	tray.tooltip = tooltip
	nid := tray.notifyData()
	nid.UFlags = w32.NIF_ICON | w32.NIF_TIP | w32.NIF_MESSAGE
	nid.HIcon = tray.icon
	copyTip(&nid, tooltip)
	if !w32.ShellNotifyIcon(w32.NIM_MODIFY, &nid) {
		if !w32.ShellNotifyIcon(w32.NIM_ADD, &nid) {
			tray.available = false
			log.Printf("tray add/modify failed: %v", windows.GetLastError())
			return
		}
	}
	tray.available = true
}

func copyTip(nid *w32.NOTIFYICONDATA, tip string) {
	utf16 := windows.StringToUTF16(tip)
	if len(utf16) > len(nid.SzTip) {
		utf16 = utf16[:len(nid.SzTip)]
	}
	copy(nid.SzTip[:], utf16)
}

func trayWndProc(hwnd uintptr, msg uint32, wparam, lparam uintptr) uintptr {
	d := trayApp
	if d == nil {
		return w32.DefWindowProc(w32.HWND(hwnd), msg, wparam, lparam)
	}
	switch msg {
	case 0x02B1: // WM_WTSSESSION_CHANGE
		if wparam == 7 || wparam == 4 || wparam == 2 { // WTS_SESSION_LOCK, remote or console disconnect
			wallet.InvalidatePaymentGrants()
			go d.wallet.revokePayments()
		}
		return 0
	case 0x0218: // WM_POWERBROADCAST
		if wparam == 4 {
			wallet.InvalidatePaymentGrants()
			go d.wallet.revokePayments()
		} // PBT_APMSUSPEND
	case wmTrayMessage:
		switch w32.LOWORD(uint32(lparam)) {
		case w32.WM_USER + 5: // NIN_BALLOONUSERCLICK
			d.finishWalletBalloon(true)
		case w32.WM_USER + 3, w32.WM_USER + 4: // NIN_BALLOONHIDE / NIN_BALLOONTIMEOUT
			d.finishWalletBalloon(false)
		case w32.WM_LBUTTONUP:
			d.toggleMainWindow()
		case w32.WM_LBUTTONDBLCLK:
			d.showMain()
		case w32.WM_RBUTTONUP:
			d.showNativeTrayMenu()
		}
		return 0
	case wmTrayUpdate:
		d.applyTrayState()
		return 0
	case w32.WM_DESTROY:
		return 0
	default:
		if taskbarCreatedMsg != 0 && msg == taskbarCreatedMsg {
			d.applyTrayState()
			return 0
		}
	}
	return w32.DefWindowProc(w32.HWND(hwnd), msg, wparam, lparam)
}

func (d *desktopApp) showNativeTrayMenu() {
	menu, callbacks := d.buildNativeTrayMenu()
	if menu == 0 {
		return
	}
	defer w32.DestroyMenu(menu)
	x, y, ok := w32.GetCursorPos()
	if !ok {
		return
	}
	w32.SetForegroundWindow(d.tray.hwnd)
	cmd := w32.TrackPopupMenuCommand(menu, w32.TPM_RETURNCMD|w32.TPM_RIGHTBUTTON|w32.TPM_NONOTIFY, int32(x), int32(y), d.tray.hwnd, nil)
	w32.PostMessage(d.tray.hwnd, 0, 0, 0)
	if callback := callbacks[uint32(cmd)]; callback != nil {
		callback()
	}
}

type trayBrowserItem struct {
	ID        string
	Name      string
	Status    string
	LocalOnly bool
}

func (d *desktopApp) trayBrowsers() []trayBrowserItem {
	if d.store == nil {
		return nil
	}
	// Frequent status updates need no copies of sites, rules or route graphs.
	browsers := d.store.Browsers()
	out := make([]trayBrowserItem, 0, len(browsers))
	for _, browser := range browsers {
		view := d.browserSummary(browser)
		out = append(out, trayBrowserItem{
			ID: view.ID, Name: view.Name, Status: view.Status, LocalOnly: view.LocalOnly,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (d *desktopApp) buildNativeTrayMenu() (w32.HMENU, map[uint32]func()) {
	menu := w32.HMENU(w32.CreatePopupMenu())
	if menu == 0 {
		return 0, nil
	}
	callbacks := make(map[uint32]func())
	nextID := func() uint32 {
		trayCommandSerial++
		return trayCommandSerial
	}
	browsers := d.trayBrowsers()
	forwards := d.forwardViews()
	appendItem := func(h w32.HMENU, flags uint32, id uint32, label string) {
		w32.AppendMenu(h, flags, uintptr(id), w32.MustStringToUTF16Ptr(label))
	}
	appendItem(menu, w32.MF_STRING|w32.MF_GRAYED, 0, traySummary(browsers))
	appendItem(menu, w32.MF_SEPARATOR, 0, "")
	id := nextID()
	appendItem(menu, w32.MF_STRING, id, "打开山水·子房")
	callbacks[id] = func() { d.showMain() }

	browserMenu := w32.HMENU(w32.CreatePopupMenu())
	if len(browsers) == 0 {
		appendItem(browserMenu, w32.MF_STRING|w32.MF_GRAYED, 0, "暂无浏览器")
	}
	for i, browser := range browsers {
		if i >= 8 {
			appendItem(browserMenu, w32.MF_STRING|w32.MF_GRAYED, 0, "更多浏览器…")
			break
		}
		browser := browser
		id := nextID()
		statusLabel := trayStatusLabel(browser.Status)
		if browser.LocalOnly {
			statusLabel = "仅本机"
		}
		appendItem(browserMenu, w32.MF_STRING, id, fmt.Sprintf("%s · %s", browser.Name, statusLabel))
		callbacks[id] = func() {
			go func() {
				d.openBrowserFromTray(OpenBrowserRequest{BrowserID: browser.ID})
			}()
		}
	}
	w32.AppendMenu(menu, w32.MF_POPUP, uintptr(browserMenu), w32.MustStringToUTF16Ptr("浏览器"))

	forwardMenu := w32.HMENU(w32.CreatePopupMenu())
	if len(forwards) == 0 {
		appendItem(forwardMenu, w32.MF_STRING|w32.MF_GRAYED, 0, "暂无转发")
	}
	for i, forward := range forwards {
		if i >= 8 {
			appendItem(forwardMenu, w32.MF_STRING|w32.MF_GRAYED, 0, "更多转发…")
			break
		}
		forward := forward
		id := nextID()
		label := forward.Name
		if label == "" {
			label = fmt.Sprintf("127.0.0.1:%d", forward.LocalPort)
		}
		if forward.Running {
			label += " · 运行中"
		} else {
			label += " · 已停止"
		}
		appendItem(forwardMenu, w32.MF_STRING, id, label)
		callbacks[id] = func() {
			go func() {
				if forward.Running {
					if err := d.setForwardRunning(forward.ID, false); err != nil {
						d.emitRuntimeError("forward:error", "", err.Error())
					}
				} else {
					d.startForwardFromTray(forward.ID, forward.ServerID)
				}
			}()
		}
	}
	w32.AppendMenu(menu, w32.MF_POPUP, uintptr(forwardMenu), w32.MustStringToUTF16Ptr("转发"))

	appendItem(menu, w32.MF_SEPARATOR, 0, "")
	id = nextID()
	appendItem(menu, w32.MF_STRING, id, "停止全部")
	callbacks[id] = func() { go d.stopAllTunnels() }
	appendItem(menu, w32.MF_SEPARATOR, 0, "")
	id = nextID()
	appendItem(menu, w32.MF_STRING, id, "退出山水·子房")
	callbacks[id] = func() { d.requestQuit() }
	return menu, callbacks
}

func (d *desktopApp) openSiteFromTray(site profile.Site) {
	d.openBrowserFromTray(OpenBrowserRequest{SiteID: site.ID, SiteName: site.Name, BrowserID: profile.SiteBrowserID(site), TunnelID: site.TunnelID, URL: site.URL})
}

func (d *desktopApp) requestQuit() {
	activeBrowsers := 0
	for _, browser := range d.trayBrowsers() {
		if !browser.LocalOnly && browser.Status != "stopped" {
			activeBrowsers++
		}
	}
	runningForwards := 0
	for _, forward := range d.forwardViews() {
		if forward.Running {
			runningForwards++
		}
	}
	if d.app == nil {
		d.quit()
		return
	}
	d.sessionMu.Lock()
	uiReady := d.uiReady
	d.sessionMu.Unlock()
	if !uiReady {
		d.quit()
		return
	}
	message := "确定退出山水·子房？"
	if activeBrowsers > 0 || runningForwards > 0 {
		message = fmt.Sprintf("还有 %d 个浏览器链路、%d 个转发在运行，退出会断开全部连接。确定退出？", activeBrowsers, runningForwards)
	}
	application.InvokeAsync(func() {
		d.showMain()
		d.app.Event.Emit("app:quit-request", map[string]any{
			"message":         message,
			"activeBrowsers":  activeBrowsers,
			"runningForwards": runningForwards,
		})
	})
}

func (d *desktopApp) toggleMainWindow() {
	if d.mainWindow == nil {
		return
	}
	if d.mainWindow.IsVisible() && !d.mainHidden {
		d.mainWindow.Hide()
		d.mainHidden = true
		d.showTrayHintOnce()
		return
	}
	d.showMain()
}

func (d *desktopApp) showTrayHintOnce() {
	if d.trayHintShown || d.app == nil {
		return
	}
	d.trayHintShown = true
	d.app.Event.Emit("app:tray-hint", map[string]string{
		"message": "山水·子房已最小化到托盘，链路保持连接",
	})
}

func trayStatusLabel(status string) string {
	switch status {
	case "connected":
		return "已连接"
	case "connecting":
		return "连接中"
	case "retrying":
		return "重连中"
	case "waiting":
		return "等待确认"
	case "failed":
		return "连接失败"
	case "local":
		return "仅本机"
	default:
		return "已停止"
	}
}

func traySummary(views []trayBrowserItem) string {
	if len(views) == 0 {
		return "暂无浏览器"
	}
	connected, retrying, stopped, local := 0, 0, 0, 0
	for _, view := range views {
		if view.LocalOnly {
			local++
			continue
		}
		switch view.Status {
		case "connected":
			connected++
		case "connecting", "retrying", "waiting":
			retrying++
		default:
			stopped++
		}
	}
	var summary string
	if retrying > 0 {
		summary = fmt.Sprintf("%d 个浏览器已连接 · %d 个连接中 · %d 个已停止", connected, retrying, stopped)
	} else if connected > 0 {
		summary = fmt.Sprintf("%d 个浏览器已连接 · %d 个已停止", connected, stopped)
	} else if stopped > 0 {
		summary = fmt.Sprintf("%d 个浏览器已停止", stopped)
	} else {
		summary = "暂无活动浏览器"
	}
	if local > 0 {
		summary += fmt.Sprintf(" · %d 个仅本机", local)
	}
	return summary
}

func tooltipForViews(views []trayBrowserItem) string {
	connected, retrying, local := 0, 0, 0
	for _, view := range views {
		if view.LocalOnly {
			local++
			continue
		}
		switch view.Status {
		case "connected":
			connected++
		case "connecting", "retrying", "waiting":
			retrying++
		}
	}
	summary := ""
	if retrying > 0 {
		summary = fmt.Sprintf("山水·子房 · %d 个浏览器已连接 · %d 个连接中", connected, retrying)
	} else {
		summary = fmt.Sprintf("山水·子房 · %d 个浏览器已连接", connected)
	}
	if local > 0 {
		summary += fmt.Sprintf(" · %d 个仅本机", local)
	}
	return summary
}

func trayStatusFor(views []trayBrowserItem) string {
	status := "stopped"
	for _, view := range views {
		if view.LocalOnly {
			continue
		}
		if view.Status == "retrying" || view.Status == "connecting" || view.Status == "waiting" {
			return "retrying"
		}
		if view.Status == "connected" {
			status = "connected"
		}
	}
	return status
}

func trayIconWithStatus(trayIcon []byte, status string) []byte {
	base, err := png.Decode(bytes.NewReader(trayIcon))
	if err != nil {
		return trayIcon
	}
	canvas := image.NewRGBA(base.Bounds())
	draw.Draw(canvas, canvas.Bounds(), base, image.Point{}, draw.Over)
	w, h := canvas.Bounds().Dx(), canvas.Bounds().Dy()
	if w < 12 || h < 12 {
		return trayIcon
	}
	var dot color.RGBA
	switch status {
	case "connected":
		dot = color.RGBA{R: 15, G: 123, B: 15, A: 255}
	case "retrying":
		dot = color.RGBA{R: 255, G: 185, B: 0, A: 255}
	default:
		dot = color.RGBA{R: 138, G: 138, B: 138, A: 255}
	}
	cx, cy, radius := w-6, h-6, 4
	for y := cy - radius; y <= cy+radius; y++ {
		for x := cx - radius; x <= cx+radius; x++ {
			dx, dy := x-cx, y-cy
			if dx*dx+dy*dy <= radius*radius {
				canvas.Set(x, y, dot)
			}
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		log.Printf("tray icon encode: %v", err)
		return trayIcon
	}
	return out.Bytes()
}
