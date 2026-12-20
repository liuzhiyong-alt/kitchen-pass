package main

import (
	"context"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
)

// TestTrayStatus 验证仅发起模式、暂停和连接故障不会混淆，且计数不依赖话题状态。
func TestTrayStatus(t *testing.T) {
	cfg := config.Default()
	h := gui.Health{Pending: 2, MCPActive: 1, Active: 3}
	got := trayStatus(cfg, h, 4, nil)
	for _, label := range []string{"飞书未连接", "2 待审批", "4 待拍板", "3 个话题进行中", "1 个 MCP 请求"} {
		if !strings.Contains(got.Tooltip, label) {
			t.Fatal(got)
		}
	}
	cfg.Listening = false
	if got := trayStatus(cfg, h, 0, nil); got.Listening || !strings.HasPrefix(got.Summary, "已暂停监听") {
		t.Fatal(got)
	}
	cfg.Mode = config.ModeMCPOnly
	cfg.Listening = true
	if got := trayStatus(cfg, h, 0, nil); !got.MCPOnly || got.Listening || !strings.HasPrefix(got.Summary, "仅发起模式") {
		t.Fatal(got)
	}
}

// TestDrainMCP 确认审批后发送未完成时，等待退出不会漏掉在途请求或继续接收新调用。
func TestDrainMCP(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	calls := &mcpRequests{next: http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		close(started)
		<-release
	})}
	go calls.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/mcp", nil))
	<-started
	calls.stopAccepting()
	w := httptest.NewRecorder()
	calls.ServeHTTP(w, httptest.NewRequest("POST", "/mcp", nil))
	if w.Code != 503 || calls.count() != 1 {
		t.Fatal(w.Code, calls.count())
	}
	close(release)
	done := make(chan struct{})
	go func() { calls.running.Wait(); close(done) }()
	select {
	case <-done:
		if calls.count() != 0 {
			t.Fatal("请求数未清零")
		}
	case <-time.After(time.Second):
		t.Fatal("请求完成后仍无法退出")
	}
}

// TestBusyUpdate 只对已经校验的包展示等待状态，任务结束后仍须用户确认。
func TestBusyUpdate(t *testing.T) {
	candidate := update.Status{State: "ready", NewVersion: "1.2.0"}
	if got := updateStatus(candidate, true); got.State != "waiting" || got.NewVersion != "1.2.0" {
		t.Fatal(got)
	}
	if got := updateStatus(candidate, false); got.State != "ready" {
		t.Fatal(got)
	}
	if got := updateStatus(update.Status{State: "downloading"}, true); got.State != "downloading" {
		t.Fatal(got)
	}
}

// TestApprovalNotice 同一请求只提醒一次，撤销后不重复通知。
func TestApprovalNotice(t *testing.T) {
	changed := make(chan struct{}, 4)
	approvals := app.NewApprovals(func() { changed <- struct{}{} })
	n := notices{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go approvals.Await(ctx, "group", "message")
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("未收到审批请求")
	}
	if !n.newApprovals(approvals) || n.newApprovals(approvals) {
		t.Fatal("新审批未提醒或重复提醒")
	}
	cancel()
	select {
	case <-changed:
	case <-time.After(time.Second):
		t.Fatal("撤销请求未更新")
	}
	if n.newApprovals(approvals) {
		t.Fatal("撤销后不应提醒")
	}
}

// TestDisplayMessage 验证多个提及只替换一次，不改变原事件。
func TestDisplayMessage(t *testing.T) {
	event := feishu.Event{Content: "@_user_1 请问 @_user_10", Mentions: []feishu.Mention{{Key: "@_user_1", Name: "助手"}, {Key: "@_user_10", Name: "小明"}}}
	if got := displayMessage(event); got != "@助手 请问 @小明" {
		t.Fatal(got)
	}
}
