package browserprotocol

// HomeLink is one clickable entry on the tunnel browser start page.
type HomeLink struct {
	Name string        `json:"name"`
	URL  string        `json:"url"`
	Site *SiteSettings `json:"site,omitempty"`
}

// SiteSettings contains only the preset settings that differ from its browser.
type SiteSettings struct {
	ID          string   `json:"id"`
	KeepLogin   bool     `json:"keepLogin"`
	Permissions []string `json:"permissions,omitempty"`
	AllowWebRTC bool     `json:"allowWebRTC,omitempty"`
}

// HomeData is the tunnel-specific content rendered on the internal start page.
// Bookmarks and forward links open in new tabs; whitelist entries are shown
// with an https link so the user can reach them without an address bar.
type HomeData struct {
	Bookmarks []HomeLink `json:"bookmarks,omitempty"`
	Forwards  []HomeLink `json:"forwards,omitempty"`
	Whitelist []string   `json:"whitelist,omitempty"`
	// WhitelistOff is set when the browser's domain whitelist is switched off. The
	// start page then marks the list as not enforced.
	WhitelistOff bool `json:"whitelistOff,omitempty"`
}
