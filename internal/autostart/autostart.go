// Package autostart 只在用户显式打开设置开关时修改当前用户的登录启动项。
package autostart

import (
	"errors"
	"os"
)

// ErrUnsupported 表示当前平台没有原生登录启动实现。
var ErrUnsupported = errors.New("当前平台不支持开机自启")

// Enabled 返回当前用户是否已注册 Kitchen Pass 的自启项。
func Enabled() (bool, error) {
	backend, err := systemBackend()
	if err != nil {
		return false, err
	}
	return backend.enabled()
}

// SetEnabled 幂等设置开机自启；不启动新进程，不修改其他软件的启动项。
func SetEnabled(enabled bool) error {
	backend, err := systemBackend()
	if err != nil {
		return err
	}
	if !enabled {
		return backend.remove()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return backend.install(exe)
}

// startupBackend 隔离系统存储，让测试只使用内存或临时文件。
type startupBackend interface {
	enabled() (bool, error)
	install(exe string) error
	remove() error
}
