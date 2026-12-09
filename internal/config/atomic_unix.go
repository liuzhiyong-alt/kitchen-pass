//go:build !windows

package config

import "os"

// replaceFile 使用同文件系统 rename 原子替换。
func replaceFile(from, to string) error { return os.Rename(from, to) }
