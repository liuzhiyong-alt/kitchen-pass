package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// signedFixture 创建签名临时 Bundle，不启动测试程序或真实应用。
func signedFixture(t *testing.T, marker string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), bundleName)
	contents := filepath.Join(bundle, "Contents")
	exe := filepath.Join(contents, "MacOS", "kitchen-pass")
	if err := os.MkdirAll(filepath.Dir(exe), 0755); err != nil {
		t.Fatal(err)
	}
	current, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bytes, err := os.ReadFile(current)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(exe, bytes, 0755); err != nil {
		t.Fatal(err)
	}
	plist := `<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.kitchenpass.fixture</string><key>CFBundleExecutable</key><string>kitchen-pass</string><key>CFBundlePackageType</key><string>APPL</string></dict></plist>`
	if err = os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0644); err != nil {
		t.Fatal(err)
	}
	resource := filepath.Join(contents, "Resources")
	if err = os.MkdirAll(resource, 0755); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(resource, "marker"), []byte(marker), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/codesign", "--force", "--sign", "-", bundle).CombinedOutput(); err != nil {
		t.Fatalf("签名测试包：%s %v", out, err)
	}
	return bundle
}

// TestDarwinInstallRollback 验证临时签名 Bundle 的原子互换与重启失败回滚。
func TestDarwinInstallRollback(t *testing.T) {
	old, next := signedFixture(t, "old"), signedFixture(t, "new")
	exe := filepath.Join(old, "Contents", "MacOS", "kitchen-pass")
	pkg := filepath.Join(t.TempDir(), "package.zip")
	cmd := exec.Command("/usr/bin/zip", "-q", "-r", pkg, bundleName)
	cmd.Dir = filepath.Dir(next)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("压缩测试包：%s %v", out, err)
	}
	bytes, err := os.ReadFile(pkg)
	if err != nil {
		t.Fatal(err)
	}
	a := Asset{Size: int64(len(bytes)), SHA256: fmt.Sprintf("%x", sha256.Sum256(bytes))}
	marker := func(want string) {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(old, "Contents", "Resources", "marker"))
		if e != nil || string(b) != want {
			t.Fatalf("Bundle 版本：%q %v，期望 %s", b, e, want)
		}
	}
	launchErr := errors.New("simulated restart failure")
	err = install(context.Background(), exe, pkg, a, func() error { return launchErr })
	if !errors.Is(err, launchErr) {
		t.Fatalf("未报告重启失败：%v", err)
	}
	marker("old")
	if err = install(context.Background(), exe, pkg, a, nil); err != nil {
		t.Fatal(err)
	}
	marker("new")
}
