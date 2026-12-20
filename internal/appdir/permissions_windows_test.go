package appdir_test

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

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
		if err != nil || acl == nil || acl.AceCount != 2 {
			t.Fatalf("unexpected ACL %s: %v %v", path, acl, err)
		}
		assertPrivateACL(t, acl, user.User.Sid, path == dir)
		if path != sidecar {
			control, _, err := sd.Control()
			if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
				t.Fatalf("ACL is not protected: %v %v", control, err)
			}
		}
	}
}

// assertPrivateACL 直接核对两条授权的二进制 SID，避免系统将管理员简写为 LA 时误判。
func assertPrivateACL(t *testing.T, acl *windows.ACL, current *windows.SID, directory bool) {
	t.Helper()
	// FILE_ALL_ACCESS 包含标准权限、同步及全部文件专用权限。
	const fullAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	var hasUser, hasSystem bool
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			t.Fatal(err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != fullAccess || ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			t.Fatalf("无效的文件访问权限: %+v", ace)
		}
		const inherit = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
		if directory && ace.Header.AceFlags&inherit != inherit {
			t.Fatal("私有目录未向文件及子目录继承权限")
		}
		// ACCESS_ALLOWED_ACE 的变长 SID 从 SidStart 所在位置开始。
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		hasUser = hasUser || sid.Equals(current)
		hasSystem = hasSystem || sid.IsWellKnown(windows.WinLocalSystemSid)
	}
	if !hasUser || !hasSystem {
		t.Fatal("仅应授权当前用户及本地系统")
	}
}
