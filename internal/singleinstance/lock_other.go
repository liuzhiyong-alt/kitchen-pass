//go:build !windows && !darwin && !linux

package singleinstance

import "errors"

// acquire 在不支持的平台明确拒绝无锁运行。
func acquire(string) (func() error, error) {
	return nil, errors.New("当前平台不支持单实例锁")
}
