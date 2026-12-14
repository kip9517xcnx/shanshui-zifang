package browserprotocol

// TabSnapshot is one open tab reported by the browser host for session
// persistence and crash recovery.
type TabSnapshot struct {
	SiteID    string `json:"siteId,omitempty"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	KeepLogin bool   `json:"keepLogin"`
}

// RestoreTab adds the configured site settings to a saved tab's address.
type RestoreTab struct {
	TabSnapshot
	PermissionOrigin string   `json:"permissionOrigin,omitempty"`
	Permissions      []string `json:"permissions,omitempty"`
	AllowWebRTC      bool     `json:"allowWebRTC,omitempty"`
}
