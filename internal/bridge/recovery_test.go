package bridge_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestApprovalLifecycle 通过真实话题数据库检查审批状态、重复事件和终态，不连接飞书。
func TestApprovalLifecycle(t *testing.T) {
	for _, action := range []string{"approve", "pause", "done", "rebind", "timeout"} {
		t.Run(action, func(t *testing.T) {
			start := make(chan struct{})
			release := make(chan struct{})
			r := safeRunner()
			r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
				res := bridge.TurnResponse{LocalThreadID: "thread", Binding: "original", RunID: "run"}
				if err := req.Progress(res, true); err != nil {
					return res, err
				}
				close(start)
				select {
				case <-ctx.Done():
					return res, ctx.Err()
				case <-release:
				}
				if action == "timeout" {
					return res, context.DeadlineExceeded
				}
				if err := req.Progress(res, false); err != nil {
					return res, err
				}
				res.Content = "approved"
				return res, nil
			}
			m := &fakeMessenger{}
			var db *store.Store
			// 在外发审批入口核对崩溃恢复边界，禁止先清理标记再异步写入草稿。
			inspect := func(ctx context.Context, reply bridge.Reply) (bool, error) {
				rows, err := db.ListTopicMessages(ctx, reply.ThreadID, 0)
				topic, e := db.GetThread(ctx, reply.ThreadID)
				if err != nil || e != nil || topic.T3Pending != "" || len(rows) != 2 || rows[1].ID != reply.DraftID || rows[1].Content != "[未发送] approved" {
					t.Error("外发审批前未持久保存本轮草稿")
					return false, errors.New("草稿缺失")
				}
				return true, nil
			}
			b, cfg, db := fixture(t, bridge.Options{Runner: r, Messenger: m, ApproveReply: inspect})
			e := event("msg", "topic", "user")
			handle(t, b, e, bridge.Accepted)
			receive(t, start)
			got := thread(t, db, "topic")
			if got.Status != store.StatusT3Waiting || got.T3Pending == "" || got.T3RunID != "run" {
				t.Fatal("未持久化审批")
			}
			handle(t, b, e, bridge.IgnoredDuplicate)
			var err error
			switch action {
			case "pause":
				err = b.SetPaused(t.Context(), "topic", true)
			case "done":
				err = b.SetDone(t.Context(), "topic", true)
			case "rebind":
				err = cfg.Update(func(c *config.Config) error { c.Processing.ProjectID = "changed"; return nil })
			}
			if err != nil {
				t.Fatal(err)
			}
			close(release)
			idle(t, b)
			got = thread(t, db, "topic")
			if got.T3Pending != "" || r.calls.Load() != 1 {
				t.Fatal("重复请求或遗留恢复标记")
			}
			if action == "approve" {
				rows, e := db.ListTopicMessages(t.Context(), "topic", 0)
				if e != nil || len(rows) != 2 || rows[1].FeishuMsgID == "" || rows[1].Content != "approved" {
					t.Fatal("发送后应原位写入唯一回执")
				}
				if len(m.sent()) != 1 || got.Status != store.StatusActive {
					t.Fatal("审批后未发送一次")
				}
			} else if len(m.sent()) != 0 {
				t.Fatal("无效请求不应发送")
			}
			if err = b.RestorePending(t.Context()); err != nil || b.ActiveCount() != 0 {
				t.Fatal("已消费的轮次不应恢复")
			}
		})
	}
}

// TestRestorePending 进程退出后恢复只读轮次，保留截止时间，重复启动不能重复派发。
func TestRestorePending(t *testing.T) {
	r := safeRunner()
	start := make(chan struct{})
	r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		res := bridge.TurnResponse{LocalThreadID: "thread", Binding: "binding", RunID: "original"}
		if err := req.Progress(res, true); err != nil {
			return res, err
		}
		close(start)
		<-ctx.Done()
		return res, ctx.Err()
	}
	b, cfg, db := fixture(t, bridge.Options{Runner: r})
	if err := cfg.Update(func(c *config.Config) error { c.Processing.Enabled = true; c.Processing.ProjectID = "p"; return nil }); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("msg", "topic", "user"), bridge.Accepted)
	receive(t, start)
	if err := b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		d, ok := ctx.Deadline()
		if req.ResumeRunID != "original" || !ok || time.Until(d) > 5*time.Second {
			return bridge.TurnResponse{}, errors.New("原运行编号或超时丢失")
		}
		return bridge.TurnResponse{LocalThreadID: "thread", Binding: "binding", RunID: "original", Content: "done"}, nil
	}
	m := &fakeMessenger{}
	next := bridge.New(cfg, db, bridge.Options{Runner: r, Messenger: m, ApproveReply: approve})
	defer next.Close(t.Context())
	for range 2 {
		if err := next.RestorePending(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	idle(t, next)
	if r.calls.Load() != 2 || len(m.sent()) != 1 || len(messages(t, db, "topic")) != 2 {
		t.Fatal("未唯一恢复")
	}
}

// TestDurableQueue 已执行的首条不重跑，后续两条在引擎退出后仍按原顺序恢复。
func TestDurableQueue(t *testing.T) {
	start := make(chan struct{})
	first := safeRunner()
	first.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		close(start)
		<-ctx.Done()
		return bridge.TurnResponse{}, ctx.Err()
	}
	b, cfg, db := fixture(t, bridge.Options{Runner: first})
	handle(t, b, event("a", "topic", "user"), bridge.Accepted)
	receive(t, start)
	for _, id := range []string{"b", "c"} {
		handle(t, b, event(id, "topic", "user"), bridge.Accepted)
	}
	if err := b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListInbox(t.Context())
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	second := safeRunner()
	var ids []string
	second.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		ids = append(ids, req.Event.MessageID)
		return bridge.TurnResponse{}, nil
	}
	next := bridge.New(cfg, db, bridge.Options{Runner: second})
	defer next.Close(t.Context())
	for range 2 {
		if err := next.RestorePending(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	handle(t, next, event("b", "topic", "user"), bridge.IgnoredDuplicate)
	idle(t, next)
	if len(ids) != 2 || ids[0] != "b" || ids[1] != "c" {
		t.Fatal(ids)
	}
	if rows, err = db.ListInbox(t.Context()); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

// TestDispatchUnknown 已领取但未取得轮次编号时，重启只提示核查，不重跑或续取旧轮次。
func TestDispatchUnknown(t *testing.T) {
	r := safeRunner()
	r.caps.NativeT3 = true
	start := make(chan struct{})
	r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		close(start)
		<-ctx.Done()
		return bridge.TurnResponse{}, ctx.Err()
	}
	b, cfg, db := fixture(t, bridge.Options{Runner: r})
	if err := cfg.Update(func(c *config.Config) error { c.Processing.Enabled = true; c.Processing.ProjectID = "p"; return nil }); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("unknown", "topic", "user"), bridge.Accepted)
	receive(t, start)
	if err := b.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	next := bridge.New(cfg, db, bridge.Options{Runner: r})
	defer next.Close(t.Context())
	for range 2 {
		if err := next.RestorePending(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	rows := messages(t, db, "topic")
	if r.calls.Load() != 1 || len(rows) != 2 || rows[1].Role != store.RoleGuard || thread(t, db, "topic").Status != store.StatusError {
		t.Fatal(rows)
	}
}

// TestHandoffRestore 在主控确认轮次后退出，核对恢复、提示词变更和已开始移交三条路径。
func TestHandoffRestore(t *testing.T) {
	for _, mode := range []string{"resume", "changed", "dispatching"} {
		t.Run(mode, func(t *testing.T) {
			r := safeRunner()
			r.caps.NativeT3 = true
			b, cfg, db := fixture(t, bridge.Options{Runner: r})
			if err := cfg.Update(func(c *config.Config) error {
				c.Processing = config.Processing{Enabled: true, Handoff: true, Strategy: "continue", ProjectID: "p", ThreadID: "main", RuntimeMode: "approval-required"}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ev := event("origin", "topic", "user")
			ready := make(chan struct{})
			res := bridge.TurnResponse{LocalThreadID: "main", RunID: "r", Binding: "binding"}
			r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
				if err := req.Progress(res, false); err != nil {
					t.Error(err)
				}
				if mode == "dispatching" {
					if err := req.BeginHandoff(); err != nil {
						t.Error(err)
					}
				}
				close(ready)
				<-ctx.Done()
				return res, ctx.Err()
			}
			handle(t, b, ev, bridge.Accepted)
			receive(t, ready)
			if err := b.Close(t.Context()); err != nil {
				t.Fatal(err)
			}
			if mode == "changed" {
				if err := cfg.Update(func(c *config.Config) error { c.Guard.SystemPrompt = "已变化"; return nil }); err != nil {
					t.Fatal(err)
				}
			}
			r.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
				if mode != "resume" || req.ResumeRunID != "r" || req.Event.Content != ev.Content || req.Event.Timestamp != ev.Timestamp {
					t.Error("恢复目标或原文不匹配")
				}
				if err := req.BeginHandoff(); err != nil {
					t.Error(err)
				}
				child := bridge.TurnResponse{LocalThreadID: "worker", RunID: "next", Binding: "binding", Content: "已完成"}
				return child, req.Progress(child, false)
			}
			next := bridge.New(cfg, db, bridge.Options{Runner: r})
			defer next.Close(t.Context())
			if err := next.RestorePending(t.Context()); err != nil {
				t.Fatal(err)
			}
			idle(t, next)
			row := thread(t, db, "topic")
			if mode == "resume" {
				if row.T3ThreadID != "worker" || r.calls.Load() != 2 {
					t.Fatal("没有恢复到独立会话")
				}
			} else if row.Status != store.StatusError || r.calls.Load() != 1 {
				t.Fatal("重启后重复移交", row.Status)
			}
		})
	}
}
