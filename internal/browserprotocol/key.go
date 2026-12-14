package browserprotocol

// SiteKey tracks all tabs for a preset by ID. Only unbound tabs use a name.
func SiteKey(id, name string) string {
	if id != "" {
		return "id:" + id
	}
	return "name:" + name
}

// PageKey identifies one browser window/page inside browserhost. The tunnel
// identity is part of the key so two tunnels can open same-named sites without
// colliding. The page key is also returned by the site-closed event.
func PageKey(site, identity string) string {
	if identity == "" {
		return site
	}
	return identity + "\x1f" + site
}
