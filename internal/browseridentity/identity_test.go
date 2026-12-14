package browseridentity

import "testing"

func TestHostDirKeyGoldenValues(t *testing.T) {
	// These values must match the pre-Route build exactly. Changing them would
	// orphan every existing WebView2 profile, cookie jar, Login Data file and
	// taskbar entry.
	if got := HostDirKey("tunnel-abc"); got != "tunnel-d8a1308579e34d0c" {
		t.Fatalf("HostDirKey = %q", got)
	}
	if got := HostDirKey(""); got != "default" {
		t.Fatalf("empty HostDirKey = %q", got)
	}
	if got := ProfileDirName("tunnel-abc"); got != "tunnel-ca2b4a91228c4b13" {
		t.Fatalf("ProfileDirName = %q", got)
	}
}

func TestIdentityForTunnelBrowser(t *testing.T) {
	identity := For("tunnel-abc", "rte-browser")
	if identity.ID != "tunnel-abc" || identity.HostKey != "tunnel-abc" ||
		identity.DataDirKey != "tunnel-d8a1308579e34d0c" ||
		identity.WebViewIdentity != "tunnel-abc" || identity.TaskbarID != "tunnel-abc" ||
		!identity.AllowExternal {
		t.Fatalf("identity = %+v", identity)
	}
	localOnly := For("brw_1", "")
	if localOnly.AllowExternal {
		t.Fatal("browser without a route allows external navigation")
	}
	if localOnly.HostKey != "brw_1" || localOnly.WebViewIdentity != "brw_1" || localOnly.TaskbarID != "brw_1" {
		t.Fatalf("new browser identity = %+v", localOnly)
	}
}

func TestIdentityForLocalBrowser(t *testing.T) {
	identity := For(LocalID, "")
	if identity.ID != LocalID || identity.HostKey != "" || identity.DataDirKey != "default" ||
		identity.WebViewIdentity != "" || identity.TaskbarID != "" || identity.AllowExternal {
		t.Fatalf("local identity = %+v", identity)
	}
}
