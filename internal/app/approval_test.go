package app

import (
	"context"
	"testing"
	"time"
)

// TestApprovalSingleUseAndCancellation 验证一次性批准、拒绝及取消不产生可复用授权。
func TestApprovalSingleUseAndCancellation(t *testing.T) {
	a := NewApprovals(nil)
	wait := func(ctx context.Context) (Approval, <-chan error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- a.Await(ctx, "测试群", "测试正文") }()
		deadline := time.After(time.Second)
		for {
			if list := a.List(); len(list) == 1 {
				return list[0], done
			}
			select {
			case <-deadline:
				t.Fatal("没有待确认请求")
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	p, done := wait(context.Background())
	if err := a.Decide(p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if a.Decide(p.ID, true) == nil {
		t.Fatal("重复授权成功")
	}
	p, done = wait(context.Background())
	if err := a.Decide(p.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("拒绝被当作批准")
	}
	ctx, cancel := context.WithCancel(context.Background())
	p, done = wait(ctx)
	cancel()
	if err := <-done; err == nil {
		t.Fatal("取消被当作批准")
	}
	if a.Decide(p.ID, true) == nil {
		t.Fatal("已取消的请求获得批准")
	}
}
