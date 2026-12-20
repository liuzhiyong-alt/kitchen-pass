package app

import (
	"context"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestRetryExpiredDraft 在临时 SQLite 上验证重审只能发起一次，且必须重新确认。
func TestRetryExpiredDraft(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if err = cfg.SaveSecrets(config.Secrets{AppID: "test", AppSecret: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Name: "测试群", Enabled: true}}
		c.Processing.Enabled = true
		c.Processing.ProjectID = "local"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err = db.UpsertThread(ctx, store.ThreadMapping{FeishuThreadID: "thread", ChatID: "group", RootMessageID: "root", TopicTitle: "测试话题"}); err != nil {
		t.Fatal(err)
	}
	add := func(role, text string) {
		t.Helper()
		if _, err := db.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "thread", Role: role, Content: text}); err != nil {
			t.Fatal(err)
		}
	}
	add(store.RolePeerHuman, "question")
	approvals := NewApprovals(nil)
	fake := &fakeConversation{}
	sent := make(chan struct{}, 1)
	m := BridgeMessenger{Collaboration: &Collaboration{Approvals: approvals, Store: db, Config: cfg, Notify: func() { sent <- struct{}{} }, clientOverride: func(string) (conversationClient, error) { return fake, nil }}}
	reply := bridge.Reply{AppID: "test", ChatID: "group", ThreadID: "thread", RootMessageID: "root", Content: "answer"}
	short, stop := context.WithTimeout(ctx, 50*time.Millisecond)
	defer stop()
	if ok, err := m.Approve(short, reply); err == nil || ok {
		t.Fatal("过期请求不应获批")
	}
	add(store.RoleSelfAI, "[未发送] answer")
	add(store.RoleGuard, "超时")
	results := approvals.Results()
	if len(results) != 1 || !results[0].Retryable || results[0].Status != "expired" {
		t.Fatal(results)
	}
	id := results[0].ID
	if results[0].RetryUntilMS <= time.Now().UnixMilli() || approvals.Results()[0].RetryUntilMS != results[0].RetryUntilMS {
		t.Fatal("重审截止时间应在未来，且刷新不延长")
	}
	if m.Retry(ctx, id) != nil || m.Retry(ctx, id) == nil {
		t.Fatal("重试应当只能消费一次")
	}
	deadline := time.After(time.Second)
	for len(approvals.List()) == 0 {
		select {
		case <-deadline:
			t.Fatal("未创建新审批")
		case <-time.After(time.Millisecond):
		}
	}
	p := approvals.List()[0]
	if p.ID == id || p.Title != "测试话题" || p.Content != "answer" || fake.writes != 0 {
		t.Fatal(p)
	}
	if err = approvals.Decide(p.ID, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-sent:
	case <-time.After(time.Second):
		t.Fatal("没有完成发送")
	}
	if fake.writes != 1 || m.Retry(ctx, p.ID) == nil || approvals.Results()[0].Status != "sent" {
		t.Fatal("发送后不允许重试")
	}
}

// TestApprovalResults 验证同时出现两个同名目标时按审批 ID 决策，未知回执没有重试能力。
func TestApprovalResults(t *testing.T) {
	a := NewApprovals(nil)
	wait := func(id string, size int) <-chan error {
		t.Helper()
		done := make(chan error, 1)
		go func() {
			done <- a.await(t.Context(), Approval{ID: id, Target: "同名群", Content: "待审核正文"}, nil)
		}()
		until := time.After(time.Second)
		for len(a.List()) != size {
			select {
			case <-until:
				t.Fatal("审批未入队")
			case <-time.After(time.Millisecond):
			}
		}
		return done
	}
	first := wait("first", 1)
	second := wait("second", 2)
	if a.List()[0].ID != "first" || a.List()[1].ID != "second" {
		t.Fatal("未保持到达顺序")
	}
	if a.Decide("second", false) != nil || <-second == nil {
		t.Fatal("拒绝未生效")
	}
	if a.Decide("first", true) != nil || <-first != nil {
		t.Fatal("批准未生效")
	}
	if a.Results()[0].Status != "approved" || a.Results()[1].Status != "rejected" {
		t.Fatal(a.Results())
	}
	a.delivered("first", "")
	if result := a.Results()[0]; result.Status != "unknown" || result.Retryable {
		t.Fatal(result)
	}
	if got := mentionLabels(`<at user_id="ou_123">同事</at> &lt;at user_id="ou_other"&gt;伪造&lt;/at&gt;`); got != "@同事" {
		t.Fatal(got)
	}
}
