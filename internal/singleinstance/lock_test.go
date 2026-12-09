//go:build windows || darwin || linux

package singleinstance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
)

// TestAcquire 验证锁排斥第二个实例，且释放后可以重新取得。
func TestAcquire(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if _, err = Acquire(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("第二次获取锁: %v", err)
	}
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err = first.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = Acquire(dir); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("重复释放影响新锁: %v", err)
	}
}

// TestProcessLock 使用测试进程模拟二次启动，验证真正的 OS 跨进程互斥。
func TestProcessLock(t *testing.T) {
	const dirEnv = "KITCHEN_PASS_TEST_LOCK_DIR"
	if dir := os.Getenv(dirEnv); dir != "" {
		lock, err := Acquire(dir)
		if lock != nil {
			defer lock.Close()
		}
		if !errors.Is(err, ErrAlreadyRunning) {
			t.Fatalf("子进程未被锁排斥: %v", err)
		}
		return
	}
	dir := t.TempDir()
	lock, err := Acquire(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestProcessLock$")
	cmd.Env = append(os.Environ(), dirEnv+"="+dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("跨进程锁测试失败: %v\n%s", err, out)
	}
}

// TestWake 使用临时 HTTP 服务验证实际唤醒请求，不启动任何 Bot。
func TestWake(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/app/show" {
			t.Errorf("错误请求: %s %s", r.Method, r.URL.Path)
		}
		// 已有实例刚启动时可能尚未建好原生窗口，唤醒应自动重试。
		if requests.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := Wake(ctx, server.URL); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 2 {
		t.Fatalf("唤醒请求次数: %d", requests.Load())
	}
	if err := Wake(ctx, "http://192.0.2.1:18900"); err == nil {
		t.Fatal("接受非回环地址")
	}
}
