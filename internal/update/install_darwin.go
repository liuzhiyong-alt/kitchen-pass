package update

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// installTarget 从标准 Bundle 的主程序路径识别安装位置。
func installTarget(exe string) (string, error) {
	target := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	if filepath.Base(exe) != "kitchen-pass" || filepath.Base(filepath.Dir(exe)) != "MacOS" || filepath.Base(filepath.Dir(filepath.Dir(exe))) != "Contents" || !strings.HasSuffix(target, ".app") {
		return "", errors.New("当前程序不在标准 .app 内")
	}
	st, err := os.Lstat(target)
	if err != nil {
		return "", err
	}
	if !st.IsDir() {
		return "", errors.New("当前应用不是普通 Bundle")
	}
	return target, nil
}

// teamID 获取 codesign 报告的 Team ID；ad-hoc 签名没有 Team ID。
func teamID(ctx context.Context, target string) (string, error) {
	out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "-dv", "--verbose=4", target).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("读取应用签名失败：%w", err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if id, ok := strings.CutPrefix(line, "TeamIdentifier="); ok {
			return id, nil
		}
	}
	return "not set", nil
}

// verifyBundle 校验新包签名，并要求已签名版本的 Team ID 保持一致。
func verifyBundle(ctx context.Context, target, staged string) error {
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", staged).CombinedOutput(); err != nil {
		return fmt.Errorf("新应用签名校验失败：%w (%s)", err, out)
	}
	old, err := teamID(ctx, target)
	if err != nil {
		return err
	}
	next, err := teamID(ctx, staged)
	if err != nil {
		return err
	}
	if old != "not set" && old != next {
		return errors.New("新应用签名 Team ID 与已安装版本不一致")
	}
	return nil
}

// replaceInstalled 同卷解包并验签，原子互换 Bundle；重启失败再互换恢复旧版本。
func replaceInstalled(ctx context.Context, target, local, dir string, restart func() error) (bool, error) {
	staged, err := extractBundle(local, dir)
	if err != nil {
		return false, err
	}
	if err = verifyBundle(ctx, target, staged); err != nil {
		return false, err
	}
	if err = ctx.Err(); err != nil {
		return false, err
	}
	if err = unix.RenamexNp(staged, target, unix.RENAME_SWAP); err != nil {
		return false, err
	}
	if restart != nil {
		if err = restart(); err != nil {
			rollback := unix.RenamexNp(staged, target, unix.RENAME_SWAP)
			return rollback != nil, errors.Join(err, rollback)
		}
	}
	return false, nil
}

// cleanupOld macOS 已在更新成功后清理旧 Bundle。
func cleanupOld(string) error { return nil }
