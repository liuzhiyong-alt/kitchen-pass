package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// fakeConversation 在内存中记录普通发送调用，绝不连接真实平台。
type fakeConversation struct {
	ordinary bool
	writes   int
	last     string
}

func (f *fakeConversation) SendTopic(_ context.Context, chat, content string, authorized bool) (feishu.Event, error) {
	f.writes++
	f.last = content
	if f.ordinary {
		return feishu.Event{MessageID: "om_start", RootMessageID: "om_start", ChatID: chat, Content: content}, nil
	}
	return feishu.Event{ThreadID: "thread", MessageID: "root", RootMessageID: "root", ChatID: chat, Content: content}, nil
}
func (f *fakeConversation) Reply(_ context.Context, root, content string, authorized bool) (feishu.Event, error) {
	f.writes++
	f.last = content
	return feishu.Event{ThreadID: "thread", MessageID: "reply", RootMessageID: root, Content: content}, nil
}
func (f *fakeConversation) ReadThread(context.Context, string, int) ([]feishu.Event, error) {
	return nil, nil
}

// TestCollaborationPersistence 验证本地审批、实际目标解析、映射、回复时间以及一次性使用。
func TestCollaborationPersistence(t *testing.T) {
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
	if err = cfg.SaveSecrets(config.Secrets{AppID: "test_app", AppSecret: "test_only"}); err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Name: "测试群", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "member", Name: "同事", BotName: "同事AI", BotOpenID: "ou_bot", UserOpenID: "ou_user"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	fake := &fakeConversation{}
	b := &Collaboration{Config: cfg, Store: db, Approvals: NewApprovals(nil), clientOverride: func(string) (conversationClient, error) { return fake, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	approve := func(request mcpserver.SendRequest) {
		t.Helper()
		finished := make(chan error, 1)
		go func() { finished <- b.AuthorizeSend(ctx, request) }()
		deadline := time.After(time.Second)
		for {
			if list := b.Approvals.List(); len(list) == 1 {
				if err := b.Approvals.Decide(list[0].ID, true); err != nil {
					t.Fatal(err)
				}
				if err := <-finished; err != nil {
					t.Fatal(err)
				}
				return
			}
			select {
			case <-deadline:
				t.Fatal("approval not created")
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	r := mcpserver.AskColleagueRequest{Colleagues: []string{"同事"}, Title: "title", Question: `say "hello" & goodbye`}
	if _, err := b.AskColleague(ctx, r); err == nil || fake.writes != 0 {
		t.Fatal("unapproved send")
	}
	approve(mcpserver.SendRequest{Ask: &r})
	result, err := b.AskColleague(ctx, r)
	if err != nil || result.FeishuThreadID != "thread" {
		t.Fatalf("ask %v %v", result, err)
	}
	if _, err = b.AskColleague(ctx, r); err == nil || fake.writes != 1 {
		t.Fatal("approval reused")
	}
	if !strings.Contains(fake.last, `say "hello" & goodbye`) || !strings.Contains(fake.last, "同事AI") {
		t.Fatal("message format mismatch")
	}
	topic, err := db.GetThread(ctx, "thread")
	if err != nil || topic.ChatName != "测试群" || topic.ParticipantsSummary != "同事" || topic.Status != store.StatusActive {
		t.Fatalf("mapping %v %v", topic, err)
	}
	topic.Status = store.StatusPaused
	topic.UpdatedAt = 1
	if err = db.UpsertThread(ctx, topic); err != nil {
		t.Fatal(err)
	}
	reply := mcpserver.ReplyThreadRequest{ThreadID: "thread", Content: "reply"}
	approve(mcpserver.SendRequest{Reply: &reply})
	if _, err = b.ReplyThread(ctx, reply); err != nil {
		t.Fatal(err)
	}
	topic, err = db.GetThread(ctx, "thread")
	if err != nil || topic.UpdatedAt <= 1 || topic.Status != store.StatusPaused {
		t.Fatalf("touch changed state %v %v", topic, err)
	}
	approve(mcpserver.SendRequest{Ask: &r})
	_ = cfg.Update(func(c *config.Config) error { c.Feishu.AllowedGroups[0].Enabled = false; return nil })
	if _, err = b.AskColleague(ctx, r); err == nil || fake.writes != 2 {
		t.Fatal("changed whitelist allowed send")
	}
	// 同一发送接口在普通群里允许缺少平台话题 ID。
	if err := cfg.Update(func(c *config.Config) error { c.Feishu.AllowedGroups[0].Enabled = true; return nil }); err != nil {
		t.Fatal(err)
	}
	fake.ordinary = true
	approve(mcpserver.SendRequest{Ask: &r})
	start, err := b.AskColleague(ctx, r)
	if err != nil || start.FeishuThreadID != "om_start" || fake.writes != 3 {
		t.Fatalf("普通群根消息建档失败 %v %v", start, err)
	}
	history, err := b.ReadThread(ctx, mcpserver.ReadThreadRequest{ThreadID: start.FeishuThreadID, Limit: 10})
	if err != nil || len(history.Messages) != 1 || history.Messages[0].FeishuMsgID != "om_start" || history.Messages[0].Role != store.RoleSelfAI {
		t.Fatalf("普通群历史读取失败 %v %v", history, err)
	}

}

// ReadRootThread 以普通群根消息模拟首次回复前的历史读取。
func (f *fakeConversation) ReadRootThread(_ context.Context, chat, root string, _ int) ([]feishu.Event, error) {
	return []feishu.Event{{MessageID: root, ChatID: chat, Content: f.last, SenderID: "test_app", SenderType: "app"}}, nil
}
