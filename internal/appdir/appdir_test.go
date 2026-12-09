package appdir_test

import (
	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
	"os"
	"path/filepath"
	"testing"
)

// TestResolveForExecutable 验证系统数据目录和便携模式，不接触真实用户配置。
func TestResolveForExecutable(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "kitchen-pass.exe")
	root, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	got, err := appdir.ResolveForExecutable(exe)
	if err != nil || got != filepath.Join(root, "kitchen-pass") {
		t.Fatalf("normal: %q %v", got, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".portable"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	got, err = appdir.ResolveForExecutable(exe)
	if err != nil || got != filepath.Join(dir, "data") {
		t.Fatalf("portable: %q %v", got, err)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Fatalf("Resolve 不应创建目录: %v", err)
	}
}
