//go:build !windows

package runner

import (
	"errors"
	"syscall"
)

// processAlive 使用信号 0 探测进程存在性，不发送真实信号。
func processAlive(pid int) bool {
	if pid <= 0 || int64(pid) > 1<<31-1 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
