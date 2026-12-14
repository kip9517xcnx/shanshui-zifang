package profile

import (
	"maps"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/sshkeys"
)

// SSHKeyNames contains explicitly added, generated or renamed key paths.
func (s *Store) SSHKeyNames() map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.state.LocalSSHKeys)
}

func (s *Store) SetSSHKeyName(path, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := cloneState(s.state)
	if next.LocalSSHKeys == nil {
		next.LocalSSHKeys = map[string]string{}
	}
	for stored := range next.LocalSSHKeys {
		if sshkeys.PathID(stored) == sshkeys.PathID(path) {
			path = stored
			break
		}
	}
	next.LocalSSHKeys[path] = strings.TrimSpace(name)
	return s.commitLocked(next)
}
