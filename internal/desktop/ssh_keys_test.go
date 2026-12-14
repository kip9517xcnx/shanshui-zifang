package desktop

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshkeys"
)

func TestLocalKeyInventoryAndPersistentNames(t *testing.T) {
	root, external := t.TempDir(), t.TempDir()
	local, err := sshkeys.Generate(root, "test", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := sshkeys.Generate(external, "second", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = sshkeys.Generate(external, "not-added", nil, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(t.TempDir(), "test.dpapi")
	s, err := profile.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetSSHKeyName(other.Path, "外部主机"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetSSHKeyName(local.Path, "旧名称"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetSSHKeyName(local.Path, "工作机"); err != nil {
		t.Fatal(err)
	}
	server := route.Server{ID: "s", Name: "work server", AuthType: route.AuthKey, KeyPath: local.Path}
	if err = s.PutServer(server); err != nil {
		t.Fatal(err)
	}
	s, err = profile.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	names := s.SSHKeyNames()
	catalog := newKeyCatalog(names, s.Servers())
	rows := map[string]localKeyView{}
	err = listLocalKeys(context.Background(), root, names, func(e sshkeys.Entry) error {
		if _, found := rows[e.Path]; found {
			t.Fatal("duplicate pair")
		}
		rows[e.Path] = catalog.view(e)
		return nil
	})
	if err != nil || len(rows) != 2 {
		t.Fatalf("inventory size=%d error=%v", len(rows), err)
	}
	if row := rows[local.Path]; row.Name != "工作机" || len(row.Servers) != 1 || row.Servers[0] != server.Name {
		t.Fatal("lost alias or server association")
	}
	if rows[other.Path].Name != "外部主机" {
		t.Fatal("external key name was not saved")
	}
	if err = os.Remove(other.Path); err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(other.Path + ".pub"); err != nil {
		t.Fatal(err)
	}
	err = listLocalKeys(context.Background(), root, names, func(e sshkeys.Entry) error { rows[e.Path] = catalog.view(e); return nil })
	if err != nil || !rows[other.Path].Unavailable || rows[other.Path].HasPrivate {
		t.Fatal("missing key became selectable")
	}
}

func TestServerKeyChangeDropsOnlyOldPassphrase(t *testing.T) {
	d := &desktopApp{}
	existing := route.Server{ID: "s", Name: "test", Host: "127.0.0.1", Port: 22, User: "test", AuthType: route.AuthKey, KeyPath: "first", KeyPassphrase: "fixture-old"}
	for _, c := range []struct{ path, pass, want string }{{"", "", "fixture-old"}, {"first", "", "fixture-old"}, {"second", "", ""}, {"second", "fixture-new", "fixture-new"}} {
		v, err := d.serverCandidate(map[string]any{"id": "s", "name": "test", "host": "127.0.0.1", "port": float64(22), "user": "test", "authType": "key", "keyPath": c.path, "keyPassphrase": c.pass}, existing, true)
		if err != nil || v.KeyPassphrase != c.want {
			t.Fatalf("wrong passphrase selection when path=%q: %v", c.path, err)
		}
	}
}
