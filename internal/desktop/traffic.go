package desktop

import "time"

// trafficLoop publishes live byte counters for running forwards.
func (d *desktopApp) trafficLoop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if d.app == nil || d.forwards == nil {
			continue
		}
		d.mu.Lock()
		quitting := d.quitting
		d.mu.Unlock()
		if quitting {
			return
		}
		running := false
		for _, status := range d.forwards.Statuses() {
			if status.Running {
				running = true
				break
			}
		}
		if running {
			d.app.Event.Emit("forward:list", d.forwardViews())
			d.emitServerList()
		}
	}
}
