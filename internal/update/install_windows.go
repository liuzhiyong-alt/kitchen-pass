package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// installTarget 只接受实际存在的普通 Windows exe 文件。
func installTarget(exe string) (string, error) {
	if !strings.EqualFold(filepath.Ext(exe), ".exe") {
		return "", errors.New("不是 Windows 应用程序")
	}
	st, err := os.Lstat(exe)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", errors.New("应用程序不是普通文件")
	}
	return exe, nil
}

// moveFile 以写透方式在同一卷移动文件，不覆盖已有旧版本。
func moveFile(from, to string) error {
	a, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	b, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(a, b, windows.MOVEFILE_WRITE_THROUGH)
}

// replaceInstalled 移走运行中旧 exe，再替换；第二次移动或重启失败时恢复旧文件。
func replaceInstalled(ctx context.Context, target, local, dir string, restart func() error) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	old := target + ".old"
	// 上一次重启可能未能删除仍被占用的旧文件；新安装前再次清理。
	if err := cleanupOld(target); err != nil {
		return false, fmt.Errorf("清理旧版本失败：%w", err)
	}
	if err := moveFile(target, old); err != nil {
		return false, fmt.Errorf("移走旧版本失败：%w", err)
	}
	if err := moveFile(local, target); err != nil {
		return false, errors.Join(err, moveFile(old, target))
	}
	if restart != nil {
		if err := restart(); err != nil {
			if e := moveFile(target, filepath.Join(dir, "failed.exe")); e != nil {
				return true, errors.Join(err, e)
			}
			return false, errors.Join(err, moveFile(old, target))
		}
	}
	return false, nil
}

// cleanupOld 仅清理目标同名旧 exe；运行中的前一版本可能仍被系统锁定，可下次重试。
func cleanupOld(exe string) error {
	path := exe + ".old"
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return errors.New("旧版本不是普通文件")
	}
	return os.Remove(path)
}
