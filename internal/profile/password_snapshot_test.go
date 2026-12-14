package profile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestPasswordChangeReopensLastCommittedSnapshot(t *testing.T) {
	p := filepath.Join(t.TempDir(), "profiles.dpapi")
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	recovery, e := s.EnablePortable("fixture-original-password")
	if e != nil {
		t.Fatal(e)
	}
	if e = s.PutServer(route.Server{ID: "last-saved"}); e != nil {
		t.Fatal(e)
	}
	if e = s.SetSSHKeyName("fixture", "alias"); e != nil {
		t.Fatal(e)
	}
	if e = s.ChangePortablePassword("fixture-original-password", "fixture-changed-password"); e != nil {
		t.Fatal(e)
	}
	s.Close()
	for _, c := range []struct{ p, pw string }{{p, "fixture-changed-password"}, {p + ".pre-password-change.bak", "fixture-original-password"}} {
		v, e := OpenPortable(c.p, c.pw)
		if e != nil {
			t.Fatal(e)
		}
		if len(v.Servers()) != 1 || v.SSHKeyNames()["fixture"] != "alias" {
			t.Fatal("saved settings rolled back")
		}
		v.Close()
	}
	b, _ := os.ReadFile(p)
	plain, e := portablevault.OpenWithRecovery(b, recovery)
	defer clear(plain)
	var state State
	if e != nil || json.Unmarshal(plain, &state) != nil || len(state.Servers) != 1 {
		t.Fatal("recovery did not unlock current data")
	}
}
