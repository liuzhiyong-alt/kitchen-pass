package appdir_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
	"golang.org/x/sys/windows"
)

// TestPrivateWindowsPaths 验证实际 Windows DACL，仅允许当前用户和系统，且数据库侧文件能继承权限。
func TestPrivateWindowsPaths(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	if err := appdir.Ensure(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "secrets.json")
	if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := appdir.PrivateFile(file); err != nil {
		t.Fatal(err)
	}
	sidecar := filepath.Join(dir, "kitchen-pass.db-wal")
	if err := os.WriteFile(sidecar, nil, 0600); err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dir, file, sidecar} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err != nil {
			t.Fatal(err)
		}
		acl, _, err := sd.DACL()
		if err != nil || acl.AceCount != 2 {
			t.Fatalf("unexpected ACL %s: %v %v", path, acl, err)
		}
		sddl := sd.String()
		if !strings.Contains(sddl, user.User.Sid.String()) || !strings.Contains(sddl, ";;;SY)") {
			t.Fatalf("unexpected DACL: %s", sddl)
		}
		if path != sidecar {
			control, _, err := sd.Control()
			if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
				t.Fatalf("ACL is not protected: %v %v", control, err)
			}
		}
	}
}
