// Package appdir 解析 Kitchen Pass 的本地数据目录。
package appdir

import (
	"os"
	"path/filepath"
)

// Resolve 返回当前可执行文件对应的数据目录，不创建目录。
func Resolve() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return ResolveForExecutable(exe)
}

// ResolveForExecutable 优先识别可执行文件同级的 .portable 标记，否则使用系统用户配置目录。
func ResolveForExecutable(exe string) (string, error) {
	dir := filepath.Dir(exe)
	info, err := os.Stat(filepath.Join(dir, ".portable"))
	if err == nil && !info.IsDir() {
		return filepath.Join(dir, "data"), nil
	}
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	root, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(root, "kitchen-pass"), nil
}
