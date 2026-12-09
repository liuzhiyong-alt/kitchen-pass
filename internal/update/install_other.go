//go:build !windows && !darwin

package update

import (
	"context"
	"errors"
)

// installTarget 非发布平台只能展示信息，不能自替换。
func installTarget(string) (string, error) { return "", errors.New("当前平台不支持自替换") }

// replaceInstalled 禁止非发布平台安装。
func replaceInstalled(context.Context, string, string, string, func() error) (bool, error) {
	return false, errors.New("当前平台不支持自替换")
}

// cleanupOld 非发布平台无需清理。
func cleanupOld(string) error { return nil }
