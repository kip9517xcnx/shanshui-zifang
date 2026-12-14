package desktop

import (
	"github.com/shanshuiapi/shanshui-zifang/internal/component"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/torruntime"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func (d *desktopApp) registerComponents(app *application.App, base string) {
	d.browserComponent = registerComponent(app, "browser", mullvadruntime.Directory(base), func(dir string, notify func(component.Progress)) *component.Manager {
		return mullvadruntime.New(dir, notify, mullvad.TestPreparedRuntime)
	})
	d.torDirectory = torruntime.Directory(base)
	registerComponent(app, "tor", d.torDirectory, func(dir string, notify func(component.Progress)) *component.Manager {
		return torruntime.New(dir, func(state component.Progress) {
			notify(state)
			if state.Phase == "ready" && d.routeManager != nil {
				go d.routeManager.RetryTor()
			}
		})
	})
}
func registerComponent(app *application.App, prefix, directory string, newManager func(string, func(component.Progress)) *component.Manager) *component.Manager {
	componentManager := newManager(directory, func(state component.Progress) { app.Event.Emit(prefix+":runtime-progress", state) })
	app.Event.On(prefix+":runtime-status-request", func(event *application.CustomEvent) {
		requestID := ""
		if data, ok := eventMap(event.Data); ok {
			requestID = stringValue(data["requestId"])
		}
		app.Event.Emit(prefix+":runtime-status", map[string]any{"requestId": requestID, "runtime": componentManager.Status()})
	})
	app.Event.On(prefix+":runtime-prepare", func(*application.CustomEvent) { componentManager.Start() })
	app.Event.On(prefix+":runtime-cancel", func(*application.CustomEvent) { componentManager.Cancel() })
	app.OnShutdown(componentManager.Close)
	return componentManager
}

func (d *desktopApp) trayNeedsTor(hops []route.ExpandedHop) bool {
	for _, hop := range hops {
		if hop.Kind == route.HopTor {
			return torruntime.Check(d.torDirectory) != nil
		}
	}
	return false
}
func (d *desktopApp) openBrowserFromTray(req OpenBrowserRequest) {
	browser, ok := d.browserByID(req.BrowserID)
	if ok && browser.RouteID != "" {
		req.ExpectedRouteID = browser.RouteID
		hops, _, err := route.ExpandRouteID(browser.RouteID, d.routeSnapshot())
		if err == nil && d.trayNeedsTor(hops) {
			d.showMain()
			d.app.Event.Emit("tor:tray-action", map[string]any{"action": "browser", "request": req})
			return
		}
	}
	if d.browserComponent != nil && d.browserComponent.Status().Phase != "ready" {
		d.showMain()
		d.app.Event.Emit("browser:tray-open", map[string]any{"request": req})
		return
	}
	if err := d.openBrowserHost(req); err != nil {
		d.emitBrowserError(err.Error())
	}
}
func (d *desktopApp) startForwardFromTray(id, serverID string) {
	hops, _, err := route.ExpandServer(serverID, d.routeSnapshot())
	if err == nil && d.trayNeedsTor(hops) {
		d.showMain()
		d.app.Event.Emit("tor:tray-action", map[string]any{"action": "forward", "id": id})
		return
	}
	if err := d.setForwardRunning(id, true); err != nil {
		d.emitRuntimeError("forward:error", "", err.Error())
	}
}

func init() {
	application.RegisterEvent[map[string]any]("browser:tray-open")
	application.RegisterEvent[map[string]any]("browser:runtime-status-request")
	application.RegisterEvent[map[string]any]("browser:runtime-status")
	application.RegisterEvent[map[string]any]("browser:runtime-prepare")
	application.RegisterEvent[map[string]any]("browser:runtime-cancel")
	application.RegisterEvent[component.Progress]("browser:runtime-progress")
	application.RegisterEvent[map[string]any]("tor:runtime-status-request")
	application.RegisterEvent[map[string]any]("tor:runtime-status")
	application.RegisterEvent[map[string]any]("tor:runtime-prepare")
	application.RegisterEvent[map[string]any]("tor:runtime-cancel")
	application.RegisterEvent[component.Progress]("tor:runtime-progress")
	application.RegisterEvent[map[string]any]("tor:tray-action")
}
