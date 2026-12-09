//go:build !windows

package appdir

import "os"

// privatePath 设置 POSIX 文件与目录权限。
func privatePath(path string, directory bool) error {
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
