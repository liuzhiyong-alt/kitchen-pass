package app

import (
	"context"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

type autoReplyRunner struct{}

// Capabilities 让测试经过本机 T3 的持久化流程。
func (autoReplyRunner) Capabilities() bridge.RunnerCapabilities {
	return bridge.RunnerCapabilities{NativeT3: true, LocalOnly: true}
}

// RunTurn 通过进度回调建立可恢复的轮次，不连接外部服务。
func (autoReplyRunner) RunTurn(_ context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
	res := bridge.TurnResponse{LocalThreadID: "local", Binding: "target", RunID: "run", Content: "收到"}
	return res, req.Progress(res, false)
}

// TestAutoReply 验证同一条真人提问从准入、生成、落库到发送只产生一份回执。
func TestAutoReply(t *testing.T) {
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
	if err = cfg.SaveSecrets(config.Secrets{AppID: "test", AppSecret: "test"}); err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Feishu.BotOpenID = "ou_self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true, Name: "测试群"}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "member", Name: "成员", UserOpenID: "ou_user", BotOpenID: "ou_self", BotName: "本机"}}
		c.Processing.Enabled = true
		c.Processing.AutoReplyConfirmed = true
		c.Processing.ProjectID = "project"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := NewApprovals(nil)
	fake := &fakeConversation{}
	m := BridgeMessenger{&Collaboration{Config: cfg, Store: db, Approvals: a, clientOverride: func(string) (conversationClient, error) { return fake, nil }}}
	b := bridge.New(cfg, db, bridge.Options{Runner: autoReplyRunner{}, Messenger: m, ApproveReply: m.Approve})
	defer b.Close(t.Context())
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	e := bridge.Event{MessageID: "root", RootMessageID: "root", ThreadID: "topic", ChatID: "group", SenderType: "user", SenderID: "ou_user", Content: "你好", Mentions: []string{"ou_self"}}
	for _, want := range []bridge.Disposition{bridge.Accepted, bridge.IgnoredDuplicate} {
		if got, err := b.Handle(ctx, e); err != nil || got != want {
			t.Fatal(got, err)
		}
		if err = b.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := db.ListTopicMessages(ctx, "topic", 0)
	if err != nil || len(rows) != 2 || rows[1].FeishuMsgID != "reply" || rows[1].Content != "收到" || fake.writes != 1 || len(a.List()) != 0 {
		t.Fatal(rows, err, fake.writes, a.List())
	}
}

// TestHumanDraftScope 确认旧回执、其他消息、机器人和护栏均不能使用本轮授权。
func TestHumanDraftScope(t *testing.T) {
	r := bridge.Reply{HumanMessageID: "question", DraftID: 2, Content: "收到"}
	source := store.TopicMessage{Role: store.RolePeerHuman, FeishuMsgID: "question"}
	draft := store.TopicMessage{Role: store.RoleSelfAI, ID: 2, Content: "[未发送] 收到"}
	if !matchesHumanDraft(r, []store.TopicMessage{source, draft}) {
		t.Fatal("同轮真人提问未匹配")
	}
	for _, kind := range []string{"guard", "bot", "mention", "sent", "wrong-source", "wrong-content", "wrong-id"} {
		reply, items := r, []store.TopicMessage{source, draft}
		switch kind {
		case "guard":
			reply.Guard = true
		case "bot":
			items[0].Role = store.RolePeerAI
		case "mention":
			reply.MentionUserIDs = []string{"ou_member"}
		case "sent":
			items[1].FeishuMsgID = "sent"
		case "wrong-source":
			reply.HumanMessageID = "another"
		case "wrong-content":
			reply.Content = "修改"
		case "wrong-id":
			reply.DraftID++
		}
		if matchesHumanDraft(reply, items) {
			t.Fatalf("错误授权 %s", kind)
		}
	}
}
