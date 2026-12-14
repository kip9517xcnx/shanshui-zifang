package mullvad

import (
	"context"
	_ "embed"
	"strings"
)

// The production window imports this module; the diagnostic browser executes
// the same implementation against its own tab's BrowsingContext.
//
//go:embed desktop/TabPermissions.sys.mjs
var tabPermissionsModule string

func (s *Session) SetPermissions(ctx context.Context, id, origin string, allowed map[string]bool, webRTC bool) (activePeers bool, err error) {
	if s.Interactive() {
		err = s.Call(ctx, "tab.policy", map[string]any{"context": id, "origin": origin, "allowed": allowed, "webRTC": webRTC}, &activePeers)
		return activePeers, err
	}
	script := strings.Replace(tabPermissionsModule, "export function", "function", 1) + `
const {NavigableManager} = ChromeUtils.importESModule("chrome://remote/content/shared/NavigableManager.sys.mjs");
setTabPermissions(NavigableManager.getBrowsingContextById(arguments[0]), arguments[1], arguments[2]);
return true;`
	return false, s.Chrome(ctx, script, []any{id, origin, allowed}, nil)
}
