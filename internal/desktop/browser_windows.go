package desktop

// Window state is independent of the route lease. Closed windows can keep a
// warm controller. Never send tab titles or addresses in a state update.
type browserWindows struct {
	Revision uint64            `json:"revision"`
	Windows  map[string]string `json:"windows"`
}

func (d *desktopApp) browserWindowsLocked() browserWindows {
	windows := make(map[string]string, len(d.browserTunnelHost))
	for key, slot := range d.browserHosts {
		if slot.starting {
			windows[slot.browserID] = "starting"
			continue
		}
		if current, open := d.browserTunnelHost[slot.browserID]; open && current == key && slot.host != nil && slot.host.Alive() {
			windows[slot.browserID] = "open"
		}
	}
	d.windowRevision++
	return browserWindows{Revision: d.windowRevision, Windows: windows}
}

func (d *desktopApp) emitBrowserWindowsLocked() {
	if d.app != nil {
		d.app.Event.Emit("browser:windows", d.browserWindowsLocked())
	}
}
