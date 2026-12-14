package browserprotocol

// WindowPlacement is the normal (restored) rectangle and maximized state of a
// tunnel browser window. Coordinates are in virtual-screen pixels.
type WindowPlacement struct {
	X         int32 `json:"x"`
	Y         int32 `json:"y"`
	Width     int32 `json:"width"`
	Height    int32 `json:"height"`
	Maximized bool  `json:"maximized,omitempty"`
}
