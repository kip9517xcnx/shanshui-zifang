package route

import "golang.org/x/crypto/ssh"

// ConnectedServerClient borrows the exact authenticated hop displayed in the
// server list, even when it is an intermediate hop. The caller must not close it.
func (m *Manager) ConnectedServerClient(id string, connectedAt int64) *ssh.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	// Multiple routes can authenticate to this server in the same millisecond.
	// Keep a stable choice so a different map iteration cannot end a sample.
	var chosen *ssh.Client
	var key string
	for name, entry := range m.sessions {
		if chosen != nil && name >= key {
			continue
		}
		for _, hop := range entry.session.hops {
			if hop.cfg.Kind != HopServer || hop.cfg.ID != id {
				continue
			}
			hop.mu.RLock()
			if hop.state == HopReady && hop.client != nil && hop.connectedAt.UnixMilli() == connectedAt {
				chosen, key = hop.client, name
			}
			hop.mu.RUnlock()
		}
	}
	return chosen
}
