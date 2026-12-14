//go:build windows

package mullvadruntime

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

func TestExtractorErrorUsesUTF8(t *testing.T) {
	root := t.TempDir()
	archive := filepath.Join(root, "损坏的安装包.exe")
	if err := os.WriteFile(archive, []byte("invalid archive"), 0600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "安装目录")
	err := extractArchive(context.Background(), archive, destination)
	if err == nil {
		t.Fatal("invalid package was accepted")
	}
	if !utf8.ValidString(err.Error()) || strings.ContainsRune(err.Error(), '\ufffd') {
		t.Fatalf("error contains invalid text: %q", err.Error())
	}
	if !strings.Contains(err.Error(), "损坏的安装包.exe") {
		t.Fatalf("Chinese file name was lost: %q", err.Error())
	}
}

// A normal portable-app user may have Modify permission without WRITE_OWNER.
// Installing the browser must work within that permission boundary.
func TestExtractWithModifyPermissions(t *testing.T) {
	archive := os.Getenv("SHANSHUI_MULLVAD_ARCHIVE")
	if archive == "" {
		t.Skip("official installer not configured")
	}
	destination := filepath.Join(t.TempDir(), "组件目录")
	if err := os.Mkdir(destination, 0755); err != nil {
		t.Fatal(err)
	}
	original, err := windows.GetNamedSecurityInfo(destination, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	originalACL, _, err := original.DACL()
	if err != nil {
		t.Fatal(err)
	}
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;OICI;0x1301bf;;;" + tokenUser.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(destination, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := windows.SetNamedSecurityInfo(destination, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.UNPROTECTED_DACL_SECURITY_INFORMATION, nil, nil, originalACL, nil); err != nil {
			t.Error(err)
		}
	})
	name, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		t.Fatal(err)
	}
	handle, openErr := windows.CreateFile(name, windows.WRITE_OWNER, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if openErr == nil {
		windows.CloseHandle(handle)
		t.Fatal("permission fixture unexpectedly grants WRITE_OWNER")
	}
	if !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
		t.Fatal(openErr)
	}
	if err := extractArchive(context.Background(), archive, destination); err != nil {
		t.Fatal(err)
	}
	if err := Check(filepath.Join(destination, "Browser")); err != nil {
		t.Fatal(err)
	}
	t.Log("official runtime extracted with Modify permission and no WRITE_OWNER")
}
