package mullvad

import (
	"context"
	_ "embed"
	"time"
)

//go:embed browser_management.js
var managementScript string

type Shortcut struct {
	Key         uint32 `json:"key"`
	Mods        uint8  `json:"mods"`
	Command     uint8  `json:"command"`
	SinglePress bool   `json:"singlePress"`
}

type ManagementEvent struct {
	Type    string `json:"type"`
	Context string `json:"context"`
	URL     string `json:"url"`
	Text    string `json:"text,omitempty"`
	Command uint8  `json:"command"`
	From    string `json:"from"`
	Epoch   uint64 `json:"epoch"`
}

func (s *Session) initializeManagement(ctx context.Context, keepLogin bool, shortcuts []Shortcut) error {
	return s.Chrome(ctx, managementScript, []any{keepLogin, shortcuts}, nil)
}

func (s *Session) GrantDownload(ctx context.Context, id string, urls []string) error {
	return s.Chrome(ctx, "window.shanshuiManagement.grant(arguments[0],arguments[1]); return true;", []any{id, urls}, nil)
}

func (s *Session) ManagementEvents(ctx context.Context, foreground bool) ([]ManagementEvent, error) {
	interval := time.Second
	if foreground {
		interval = 75 * time.Millisecond
	}
	if time.Since(s.lastManagement) < interval {
		return nil, nil
	}
	s.lastManagement = time.Now()
	var events []ManagementEvent
	err := s.Chrome(ctx, "return window.shanshuiManagement.events.splice(0);", nil, &events)
	return events, err
}
