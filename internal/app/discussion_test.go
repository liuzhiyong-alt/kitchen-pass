package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestDiscussionScope 验证首次逐条确认、固定对端、撤销、配置变化和结论停止。
func TestDiscussionScope(t *testing.T) {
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
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "对端", BotName: "对端", BotOpenID: "ou_peer"}}
		// 真人提问允许自动发送时，未授权的机器人仍须先申请讨论。
		c.Processing.Enabled = true
		c.Processing.AutoReplyConfirmed = true
		c.Processing.ProjectID = "project"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err = db.UpsertThread(ctx, store.ThreadMapping{FeishuThreadID: "topic", RootMessageID: "root", ChatID: "group"}); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{store.RolePeerAI, store.RoleSelfAI} {
		if _, err = db.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "topic", Role: role, Content: "证据"}); err != nil {
			t.Fatal(err)
		}
	}
	a := NewApprovals(nil)
	fake := &fakeConversation{}
	m := BridgeMessenger{&Collaboration{Config: cfg, Store: db, Approvals: a, clientOverride: func(string) (conversationClient, error) { return fake, nil }}}
	r := bridge.Reply{DraftID: 2, PeerBot: "ou_peer", ThreadID: "topic", RootMessageID: "root", ChatID: "group", AppID: "test", Content: "【追问】依据？"}
	done := make(chan error, 1)
	go func() { _, err := m.Approve(ctx, r); done <- err }()
	for len(a.List()) == 0 && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
	}
	if len(a.List()) != 1 || a.List()[0].DiscussionPeer != "对端" || fake.writes != 0 {
		t.Fatal(a.List())
	}
	id := a.List()[0].ID
	if err = a.DecideDiscussion(id); err != nil {
		t.Fatal(err)
	}
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if _, err = m.SendReply(ctx, r); err != nil || !strings.Contains(fake.last, "ou_peer") {
		t.Fatal(err, fake.last)
	}
	s, _ := discussionTarget(cfg.Snapshot(), r)
	if a.discussionID(s, "") != id {
		t.Fatal("未绑定讨论")
	}
	for _, field := range []*string{&s.Chat, &s.Peer, &s.Thread, &s.Root, &s.App} {
		original := *field
		*field = "other"
		if a.discussionID(s, "") != "" {
			t.Fatal("跨范围复用")
		}
		*field = original
	}
	r.Content = "【结论】无需重投"
	if ok, err := m.Approve(ctx, r); err != nil || !ok {
		t.Fatal(err)
	}
	if _, err = m.SendReply(ctx, r); err != nil || strings.Contains(fake.last, "<at") || len(a.Discussions()) != 0 || fake.writes != 2 {
		t.Fatal(err, fake.last)
	}
	if _, err = m.SendReply(ctx, r); err == nil {
		t.Fatal("重复发送")
	}
}

// TestDiscussionRevocation 验证授权截止、主动停止和次数上限均禁止再次使用。
func TestDiscussionRevocation(t *testing.T) {
	for _, mode := range []string{"stop", "expiry", "limit", "changed"} {
		a := NewApprovals(nil)
		s := discussionScope{Thread: "topic", Peer: "peer"}
		d := Discussion{ID: "grant", Remaining: 2, Until: time.Now().Add(time.Minute).UnixMilli(), scope: s, active: true}
		if mode == "expiry" {
			d.Until = 1
		}
		if mode == "limit" {
			d.Remaining = 1
		}
		a.discussions = map[string]Discussion{"topic": d}
		p := sendPlan{scope: s, ask: true, grant: d.ID}
		if mode == "stop" {
			a.StopDiscussion(d.ID)
		}
		if mode == "changed" {
			p.scope.Binding[0] = 1
		}
		if mode == "limit" && !a.consumeDiscussion(p) {
			t.Fatal("最后一次未成功")
		}
		if a.consumeDiscussion(p) {
			t.Fatal(mode)
		}
	}
}
