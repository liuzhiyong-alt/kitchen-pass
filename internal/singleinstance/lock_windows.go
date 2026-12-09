package singleinstance

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// acquire 通过 Named Mutex 的句柄寿命锁定当前数据目录，进程异常退出时自动释放。
func acquire(dir string) (func() error, error) {
	name := fmt.Sprintf("Local\\KitchenPass-%x", sha256.Sum256([]byte(strings.ToLower(dir))))
	ptr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateMutex(nil, false, ptr)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(handle)
		return nil, ErrAlreadyRunning
	}
	if err != nil {
		return nil, err
	}
	return func() error { return windows.CloseHandle(handle) }, nil
}
