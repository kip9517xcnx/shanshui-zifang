//go:build windows

package sshkeys

import (
	"context"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestGeneratedPrivateFileIsUserOnly(t *testing.T) {
	e, err := Generate(t.TempDir(), "acl", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	sd, err := windows.GetNamedSecurityInfo(e.Path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatal("expected a single explicit private-file access rule")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err = windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || !strings.Contains(sd.String(), user.User.Sid.String()) {
		t.Fatal("private file may be accessible to other users")
	}
}

func TestOfflinePrivateFileIsNotOpenedThroughItsPublicSidecar(t *testing.T) {
	dir := t.TempDir()
	key, err := Generate(dir, "offline", nil, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path, err := windows.UTF16PtrFromString(key.Path)
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := windows.GetFileAttributes(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = windows.SetFileAttributes(path, attrs|windows.FILE_ATTRIBUTE_OFFLINE); err != nil {
		t.Fatal(err)
	}
	defer windows.SetFileAttributes(path, attrs)
	var found []Entry
	err = Scan(context.Background(), dir, func(e Entry) error { found = append(found, e); return nil })
	if err != nil || len(found) != 1 || found[0].HasPrivate || found[0].PublicKey != key.PublicKey {
		t.Fatal("offline private file should leave a public-only entry")
	}
}
