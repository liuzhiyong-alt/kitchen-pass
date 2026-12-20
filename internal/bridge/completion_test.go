package bridge_test

import (
	"context"
	"errors"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestCompletionLifecycle 验证收件、回执、失败、手动重开和暂停的优先级。
func TestCompletionLifecycle(t *testing.T) {
	r := safeRunner()
	m := &fakeMessenger{}
	b, _, db := fixture(t, bridge.Options{Runner: r, Messenger: m, ApproveReply: approve})
	receive := func(id string) {
		e := event(id, "topic", "app")
		e.Content = "【反馈】两个选项"
		e.Terminal = true
		handle(t, b, e, bridge.Accepted)
		idle(t, b)
	}
	check := func(status string) {
		t.Helper()
		if got := thread(t, db, "topic").Status; got != status {
			t.Fatalf("期望 %s，实际 %s", status, got)
		}
	}
	handle(t, b, event("start", "topic", "app"), bridge.Accepted)
	idle(t, b)
	receive("end")
	check(store.StatusDone)
	if r.calls.Load() != 1 {
		t.Fatal("反馈触发了额外执行")
	}
	if err := b.SetDone(t.Context(), "topic", false); err != nil {
		t.Fatal(err)
	}
	check(store.StatusActive)
	if err := b.SetPaused(t.Context(), "topic", true); err != nil {
		t.Fatal(err)
	}
	receive("late")
	check(store.StatusPaused)
	if err := b.SetPaused(t.Context(), "topic", false); err != nil {
		t.Fatal(err)
	}
	r.run = func(context.Context, bridge.TurnRequest) (bridge.TurnResponse, error) {
		return bridge.TurnResponse{Content: "【结论】已核实"}, nil
	}
	handle(t, b, event("out", "topic", "user"), bridge.Accepted)
	idle(t, b)
	check(store.StatusDone)
	if err := b.SetDone(t.Context(), "topic", false); err != nil {
		t.Fatal(err)
	}
	m.err = errors.New("网络中断")
	handle(t, b, event("failed", "topic", "user"), bridge.Accepted)
	idle(t, b)
	check(store.StatusError)
}
