// Package singleinstance 在主进程启动 HTTP 和飞书监听前提供跨进程互斥。
package singleinstance

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"sync"
	"time"
)

// ErrAlreadyRunning 表示已有实例持有该数据目录的锁。
var ErrAlreadyRunning = errors.New("Kitchen Pass 已在运行")

// Lock 持有操作系统互斥资源；必须在后台服务停止后释放。
type Lock struct {
	once    sync.Once
	release func() error
	err     error
}

// Acquire 在指定数据目录上尝试获取单实例锁，不等待其他实例退出。
func Acquire(dir string) (*Lock, error) {
	absolute, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	release, err := acquire(absolute)
	if err != nil {
		return nil, err
	}
	return &Lock{release: release}, nil
}

// Close 释放锁，多次调用是安全的。
func (l *Lock) Close() error {
	l.once.Do(func() { l.err = l.release() })
	return l.err
}

// Wake 请求已运行实例打开主窗口。ctx 应设置短超时，用于等待正在启动的 HTTP 服务。
func Wake(ctx context.Context, baseURL string) error {
	u, err := url.Parse(baseURL)
	if err != nil {
		return err
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || ip == nil || !ip.IsLoopback() || u.User != nil {
		return errors.New("单实例唤醒只允许本机 HTTP 地址")
	}
	u.Path, u.RawPath, u.RawQuery, u.Fragment = "/api/app/show", "", "", ""
	client := &http.Client{
		Timeout:       time.Second,
		Transport:     &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), nil)
		if err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			err = fmt.Errorf("唤醒请求返回 HTTP %d", resp.StatusCode)
		}
		// 第二次启动可能发生在第一个实例的 HTTP 服务就绪前。
		select {
		case <-ctx.Done():
			return fmt.Errorf("唤醒已有实例失败: %w (%v)", ctx.Err(), err)
		case <-time.After(150 * time.Millisecond):
		}
	}
}
