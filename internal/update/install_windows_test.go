package update

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestWindowsInstallRollback 只替换临时测试文件，模拟重启错误验证回滚，再验证成功路径。
func TestWindowsInstallRollback(t *testing.T) {
	exe := fixtureExecutable(t)
	dir := t.TempDir()
	pkg := filepath.Join(dir, "package")
	data := []byte("new fixture")
	if err := os.WriteFile(pkg, data, 0600); err != nil {
		t.Fatal(err)
	}
	a := Asset{Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	restartErr := errors.New("simulated restart failure")
	err := install(context.Background(), exe, pkg, a, func() error { return restartErr })
	if !errors.Is(err, restartErr) {
		t.Fatalf("未报告重启失败：%v", err)
	}
	if b, e := os.ReadFile(exe); e != nil || string(b) != "old fixture" {
		t.Fatalf("旧文件未恢复：%q %v", b, e)
	}
	if _, err = os.Stat(exe + ".old"); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("旧备份仍存在：%v", err)
	}
	// 模拟上一次重启时旧进程仍占用文件，之后留下可清理的备份。
	if err = os.WriteFile(exe+".old", []byte("previous fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = install(context.Background(), exe, pkg, a, nil); err != nil {
		t.Fatal(err)
	}
	if b, e := os.ReadFile(exe); e != nil || string(b) != string(data) {
		t.Fatalf("新文件未替换：%q %v", b, e)
	}
	if b, e := os.ReadFile(exe + ".old"); e != nil || string(b) != "old fixture" {
		t.Fatalf("旧备份缺失：%q %v", b, e)
	}
	if err = cleanupOld(exe); err != nil {
		t.Fatal(err)
	}
}
