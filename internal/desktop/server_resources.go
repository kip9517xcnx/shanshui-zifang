package desktop

import (
	"context"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/servermetrics"
	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/crypto/ssh"
)

type resourceTarget struct {
	ID          string `json:"id"`
	ConnectedAt int64  `json:"connectedAt"`
}
type serverReading struct {
	resourceTarget
	servermetrics.Usage
}

func (d *desktopApp) registerServerResources(app *application.App) {
	collector := servermetrics.NewCollector()
	app.HandleStream("server-resources", func(conn *application.StreamConn) {
		if w := conn.Window(); w == nil || d.mainWindow == nil || w.ID() != d.mainWindow.ID() || d.portableLocked || d.routeManager == nil {
			return
		}
		ctx, cancel := context.WithCancel(conn.Context())
		defer cancel()
		manager := d.routeManager
		watching := map[resourceTarget]context.CancelFunc{}
		for {
			var targets []resourceTarget
			if conn.ReceiveJSON(&targets) != nil {
				return
			}
			next := make(map[resourceTarget]context.CancelFunc, len(targets))
			for _, target := range targets {
				if target.ID == "" || target.ConnectedAt <= 0 || next[target] != nil {
					continue
				}
				if stop, ok := watching[target]; ok {
					next[target] = stop
					delete(watching, target)
					continue
				}
				if manager.ConnectedServerClient(target.ID, target.ConnectedAt) == nil {
					continue
				}
				worker, stop := context.WithCancel(ctx)
				next[target] = stop
				go watchServerResources(worker, manager, collector, target, func(r serverReading) error { return conn.SendJSON(r) })
			}
			for _, stop := range watching {
				stop()
			}
			watching = next
		}
	})
}

func watchServerResources(ctx context.Context, manager *route.Manager, collector *servermetrics.Collector, target resourceTarget, publish func(serverReading) error) {
	var last servermetrics.Sample
	var previous *ssh.Client
	for ctx.Err() == nil {
		reading := serverReading{resourceTarget: target}
		client := manager.ConnectedServerClient(target.ID, target.ConnectedAt)
		if client == nil {
			_ = publish(reading)
			return
		}
		sample, err := collector.Read(ctx, client)
		if ctx.Err() != nil {
			return
		}
		current := manager.ConnectedServerClient(target.ID, target.ConnectedAt)
		delay := 5 * time.Second
		switch {
		case current != client || err == servermetrics.ErrInProgress:
			previous = nil
			delay = time.Second
		case err != nil:
			previous = nil
			delay = 30 * time.Second
		default:
			if previous != client {
				last = servermetrics.Sample{}
				delay = time.Second
			}
			reading.Usage = sample.UsageSince(last)
			last, previous = sample, client
		}
		if publish(reading) != nil || current == nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
}
