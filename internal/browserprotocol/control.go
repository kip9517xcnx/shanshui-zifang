package browserprotocol

// Command travels from the manager to a browser process over its control pipe.
type Command struct {
	TabID                  string           `json:"tabId,omitempty"`
	SiteID                 string           `json:"siteId,omitempty"`
	PermissionOrigin       string           `json:"permissionOrigin,omitempty"`
	ID                     int64            `json:"id"`
	RestoreTabs            []RestoreTab     `json:"restoreTabs,omitempty"`
	Cmd                    string           `json:"cmd"`
	Site                   string           `json:"site,omitempty"`
	Identity               string           `json:"identity,omitempty"`
	URL                    string           `json:"url,omitempty"`
	HTML                   string           `json:"html,omitempty"`
	Username               string           `json:"username,omitempty"`
	Password               string           `json:"password,omitempty"`
	TunnelName             string           `json:"tunnelName,omitempty"`
	Status                 string           `json:"status,omitempty"`
	AllowHosts             []string         `json:"allowHosts,omitempty"`
	Decision               string           `json:"decision,omitempty"`
	KeepLogin              bool             `json:"keepLogin,omitempty"`
	Permissions            []string         `json:"permissions,omitempty"`
	AllowWebRTC            bool             `json:"allowWebRTC,omitempty"`
	AllowExternal          bool             `json:"allowExternal,omitempty"`
	DisableDomainWhitelist bool             `json:"disableDomainWhitelist,omitempty"`
	LocalOrigins           []string         `json:"localOrigins,omitempty"`
	Home                   HomeData         `json:"home,omitempty"`
	Theme                  string           `json:"theme,omitempty"`
	TimeZone               string           `json:"timeZone,omitempty"`
	Count                  int              `json:"count,omitempty"`
	Window                 *WindowPlacement `json:"window,omitempty"`
	Error                  string           `json:"error,omitempty"`
	OK                     bool             `json:"ok,omitempty"`
	Message                string           `json:"message,omitempty"`
}

// Event is either a reply with a request ID or an unsolicited notification.
type Event struct {
	// For tab-closed, nil identifies an older sender. A present empty ID is
	// an unsaved tab, distinct from a named preset with the same title.
	SiteID        *string          `json:"siteId,omitempty"`
	ActivePeers   bool             `json:"activePeers,omitempty"`
	SiteStillOpen bool             `json:"siteStillOpen,omitempty"`
	ID            int64            `json:"id,omitempty"`
	Event         string           `json:"event,omitempty"`
	OK            bool             `json:"ok,omitempty"`
	Error         string           `json:"error,omitempty"`
	Site          string           `json:"site,omitempty"`
	TunnelID      string           `json:"tunnelId,omitempty"`
	TunnelName    string           `json:"tunnelName,omitempty"`
	TabID         string           `json:"tabId,omitempty"`
	TabName       string           `json:"tabName,omitempty"`
	Title         string           `json:"title,omitempty"`
	URL           string           `json:"url,omitempty"`
	Status        string           `json:"status,omitempty"`
	Loading       bool             `json:"loading,omitempty"`
	CanGoBack     bool             `json:"canGoBack,omitempty"`
	CanGoForward  bool             `json:"canGoForward,omitempty"`
	Blocked       int64            `json:"blocked,omitempty"`
	LastTarget    string           `json:"lastTarget,omitempty"`
	LastReason    string           `json:"lastReason,omitempty"`
	TrackingLevel int32            `json:"trackingLevel,omitempty"`
	Host          string           `json:"host,omitempty"`
	Tabs          []TabSnapshot    `json:"tabs,omitempty"`
	Restore       bool             `json:"restore,omitempty"`
	Remember      bool             `json:"remember,omitempty"`
	Decision      string           `json:"decision,omitempty"`
	Window        *WindowPlacement `json:"window,omitempty"`
	Username      string           `json:"username,omitempty"`
	Password      string           `json:"password,omitempty"`

	ClosedRestoreTab *TabSnapshot `json:"closedRestoreTab,omitempty"`
}
