package desktop

import (
	"sort"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/torruntime"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func (d *desktopApp) torSessions() []route.Status {
	sessions := make([]route.Status, 0)
	if d.routeManager == nil {
		return sessions
	}
	for _, status := range d.routeManager.Statuses() {
		for _, hop := range status.Hops {
			if hop.Kind == route.HopTor {
				sessions = append(sessions, status)
				break
			}
		}
	}
	sort.Slice(sessions, func(i, j int) bool { return sessions[i].SessionKey < sessions[j].SessionKey })
	return sessions
}

func (d *desktopApp) onTorSessions(event *application.CustomEvent) {
	data, _ := eventMap(event.Data)
	d.app.Event.Emit("tor:sessions", map[string]any{
		"requestId": stringValue(data["requestId"]),
		"sessions":  d.torSessions(),
	})
}

func (d *desktopApp) onTorCircuits(event *application.CustomEvent) {
	data, _ := eventMap(event.Data)
	requestID := stringValue(data["requestId"])
	sessionKey := stringValue(data["sessionKey"])
	hopIndex := intValue(data["hopIndex"])
	go func() {
		reportError := func(message string) {
			d.emitRuntimeError("tor:circuits-error", requestID, message)
		}
		manager := d.routeManager
		if manager == nil {
			reportError("链路会话已关闭")
			return
		}
		session, ok := manager.Session(sessionKey)
		if !ok {
			reportError("链路会话已关闭")
			return
		}
		torClient := session.TorClient(hopIndex)
		client, ok := torClient.(interface {
			Circuits() ([]torruntime.Circuit, error)
		})
		if !ok {
			reportError("Tor 尚未连接")
			return
		}
		circuits, err := client.Circuits()
		if err != nil {
			reportError(err.Error())
			return
		}
		if current, ok := manager.Session(sessionKey); !ok || current != session || session.TorClient(hopIndex) != torClient {
			reportError("Tor 连接已更改")
			return
		}
		d.app.Event.Emit("tor:circuits", map[string]any{"requestId": requestID, "circuits": circuits})
	}()
}
