package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"
	"time"
)

// TestResumeAfterApproval 同时覆盖显式等待与本机 0.1.16 仍报告 running 的审批。
func TestResumeAfterApproval(t *testing.T) {
	for _, status := range []string{"waiting", "running"} {
		t.Run(status, func(t *testing.T) {
			var waits, submits atomic.Int32
			r := toolServer(t, func(name string, args map[string]any) string {
				switch name {
				case "t3_project_read":
					return `{"id":"p"}`
				case "t3_thread_launch":
					submits.Add(1)
					return `{"threadId":"t","runId":"r"}`
				case "t3_thread_wait":
					if args["threadId"] != "t" || args["runId"] != "r" {
						t.Error("未锁定本轮")
					}
					if waits.Add(1) == 1 {
						return fmt.Sprintf(`{"threadId":"t","runId":"r","status":%q,"timedOut":true}`, status)
					}
					return `{"threadId":"t","runId":"r","status":"completed"}`
				case "t3_thread_read":
					if args["limit"] == float64(1) {
						return `{"thread":{"threadId":"t","projectId":"p","runtimeMode":"approval-required","activeRunId":"r","pendingRequestCount":1}}`
					}
					return `{"items":[{"type":"assistant_message","runId":"r","sourceThreadId":"t","text":"ok"},{"type":"assistant_message","runId":"other","sourceThreadId":"t","text":"wrong"}]}`
				default:
					t.Errorf("不应调用 %s", name)
					return "{}"
				}
			})
			var states []bool
			req := TurnRequest{ProjectID: "p", Prompt: "test", RequestID: "m", Progress: func(res TurnResponse, waiting bool) error { states = append(states, waiting); return nil }}
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			got, err := r.RunTurn(ctx, req)
			if err != nil || got.Content != "ok" || submits.Load() != 1 || !slices.Equal(states, []bool{false, true, false}) {
				t.Fatal(got, err, states)
			}
		})
	}
}

// TestCancelAwaitingApproval 恢复只允许读取原轮，取消后不再查询或另发消息。
func TestCancelAwaitingApproval(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := toolServer(t, func(name string, args map[string]any) string {
		switch name {
		case "t3_thread_read":
			return `{"thread":{"threadId":"t","projectId":"p","runtimeMode":"approval-required","activeRunId":"r","pendingRequestCount":1}}`
		case "t3_thread_wait":
			return `{"threadId":"t","runId":"r","status":"waiting"}`
		default:
			t.Errorf("恢复不应调用 %s", name)
			return "{}"
		}
	})
	_, err := r.ResumeTurn(ctx, TurnRequest{ThreadID: "t", ProjectID: "p", Progress: func(_ TurnResponse, waiting bool) error {
		if waiting {
			cancel()
		}
		return nil
	}}, "r")
	if !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

// TestPendingChildProgress 防止主控提前结束时将进度当成可发送的答复。
func TestPendingChildProgress(t *testing.T) {
	r := toolServer(t, func(name string, args map[string]any) string {
		switch name {
		case "t3_thread_read":
			return `{"thread":{"threadId":"main","projectId":"p","runtimeMode":"approval-required"},"items":[{"type":"assistant_message","sourceThreadId":"main","runId":"r","text":"已派出，稍后回复"}]}`
		case "t3_thread_wait":
			return `{"threadId":"main","runId":"r","status":"completed","hasPendingChildRuns":true}`
		default:
			t.Error(name)
			return "{}"
		}
	})
	out, err := r.ResumeTurn(t.Context(), TurnRequest{ThreadID: "main", ProjectID: "p"}, "r")
	if err == nil || out.Content != "" {
		t.Fatal("错误采纳了进度", out)
	}
}
