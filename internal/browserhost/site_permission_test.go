//go:build windows

package browserhost

import "testing"

func TestSitePermissionUpdatesEveryCopyByID(t *testing.T) {
	tab := func(id string) *browserTab {
		return &browserTab{name: "same display name", page: &Page{siteID: id, permissionOrigin: "https://site.test:443", permissions: []string{"notifications"}, allowedPermissions: permissionSet([]string{"notifications"})}}
	}
	first, copy, unrelated, blank := tab("preset"), tab("preset"), tab("other"), &browserTab{name: "same display name"}
	w := &TunnelWindow{tabs: []*browserTab{unrelated, first, blank, copy}}
	if err := w.UpdateTabPermissions("preset", "https://site.test:443", nil); err != nil {
		t.Fatal(err)
	}
	if first.page.allowedPermissions["notifications"] || copy.page.allowedPermissions["notifications"] || !unrelated.page.allowedPermissions["notifications"] {
		t.Fatal("revocation missed a copy or changed an unrelated preset")
	}
	if err := w.UpdateTabPermissions("preset", "https://changed.test:443", []string{"camera"}); err != nil || first.page.allowedPermissions["camera"] || copy.page.allowedPermissions["camera"] {
		t.Fatal("changed preset origin authorized old documents")
	}
	if first.page.childTabOptions().SiteID != "preset" || w.tabPageOptions(copy).SiteID != "preset" {
		t.Fatal("a child or duplicate lost its policy identity")
	}
}
