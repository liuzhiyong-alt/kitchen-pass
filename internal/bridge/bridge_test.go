package bridge_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// fakeRunner 仅在进程内记录请求，不连接执行服务，不读写外部系统。
type fakeRunner struct {
	caps  bridge.RunnerCapabilities
	calls atomic.Int32
	run   func(context.Context, bridge.TurnRequest) (bridge.TurnResponse, error)
}

// Capabilities 返回本地测试明确设置的能力。
func (r *fakeRunner) Capabilities() bridge.RunnerCapabilities { return r.caps }

// RunTurn 记录调用次数并运行指定的测试逻辑。
func (r *fakeRunner) RunTurn(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
	r.calls.Add(1)
	if r.run != nil {
		return r.run(ctx, req)
	}
	return bridge.TurnResponse{Content: "本地测试答复", LocalThreadID: "local-" + req.Event.ThreadID}, nil
}

// safeRunner 创建只运行本地固定测试答复的 fake。
func safeRunner() *fakeRunner {
	return &fakeRunner{caps: bridge.RunnerCapabilities{EnforcedReadOnly: true, LocalOnly: true}}
}

// fakeMessenger 在内存中保存发送请求，不向真实聊天发送消息。
type fakeMessenger struct {
	mu      sync.Mutex
	replies []bridge.Reply
	err     error
}

// SendReply 保存已批准的请求并返回虚构的平台消息 ID。
func (m *fakeMessenger) SendReply(ctx context.Context, reply bridge.Reply) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.replies = append(m.replies, reply)
	if m.err != nil {
		return "", m.err
	}
	return fmt.Sprintf("fake-sent-%d", len(m.replies)), nil
}

// sent 返回已记录请求的独立副本。
func (m *fakeMessenger) sent() []bridge.Reply {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]bridge.Reply(nil), m.replies...)
}

// approve 明确授权测试范围内的普通文本，仅供 fake 使用。
func approve(context.Context, bridge.Reply) (bool, error) { return true, nil }

// fixture 使用独立临时目录中的实际配置管理器和 SQLite，其他能力全部注入本地 fake。
func fixture(t *testing.T, opts bridge.Options) (*bridge.Bridge, *config.Manager, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.Update(func(c *config.Config) error {
		c.Feishu.BotOpenID, c.Feishu.BotName = "bot-self", "本机 AI"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Name: "协作群", Enabled: true}, {ID: "disabled"}, {ID: "other-group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "self", Name: "自己", BotOpenID: "bot-self", UserOpenID: "user-self"}, {ID: "peer", Name: "同事", BotOpenID: "bot-peer", UserOpenID: "user-peer", BotName: "同事 AI"}}
		c.Guard.MaxBotTurns, c.Guard.TimeoutSeconds = 2, 5
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := bridge.New(cfg, db, opts)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := b.Close(ctx); err != nil {
			t.Error(err)
		}
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return b, cfg, db
}

// event 创建明确来自已知同事的事件，测试按需修改单一字段。
func event(id, thread, senderType string) bridge.Event {
	sender := "user-peer"
	if senderType == "app" {
		sender = "bot-peer"
	}
	return bridge.Event{MessageID: id, ThreadID: thread, RootMessageID: "root-" + thread, ChatID: "group", SenderID: sender, SenderType: senderType, Content: "测试消息 " + id, Mentions: []string{"bot-self"}, Timestamp: 1000}
}

// handle 验证接入返回值，不等待后台执行。
func handle(t *testing.T, b *bridge.Bridge, e bridge.Event, want bridge.Disposition) {
	t.Helper()
	got, err := b.Handle(context.Background(), e)
	if err != nil || got != want {
		t.Fatalf("Handle(%s): got %q, %v; want %q", e.MessageID, got, err, want)
	}
}

// idle 在有界时间内等待后台任务结束。
func idle(t *testing.T, b *bridge.Bridge) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := b.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
}

// thread 查询实际持久话题状态。
func thread(t *testing.T, db *store.Store, id string) store.ThreadMapping {
	t.Helper()
	result, err := db.GetThread(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// messages 查询实际持久消息明细。
func messages(t *testing.T, db *store.Store, id string) []store.TopicMessage {
	t.Helper()
	result, err := db.ListTopicMessages(context.Background(), id, 0)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// receive 等待来自本地 fake 的信号，不依赖定时猜测调度结果。
func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(4 * time.Second):
		t.Fatal("等待 fake 信号超时")
		var zero T
		return zero
	}
}

// TestFiltersAndDedup 验证五层过滤、额外的团队身份校验及持久去重。
func TestFiltersAndDedup(t *testing.T) {
	runner, messenger := safeRunner(), &fakeMessenger{}
	b, cfg, db := fixture(t, bridge.Options{Runner: runner, Messenger: messenger, ApproveReply: approve})
	cases := []struct {
		name   string
		change func(*bridge.Event)
		want   bridge.Disposition
	}{
		{"disabled group", func(e *bridge.Event) { e.ChatID = "disabled" }, bridge.IgnoredGroup},
		{"unknown group", func(e *bridge.Event) { e.ChatID = "unknown" }, bridge.IgnoredGroup},
		{"self", func(e *bridge.Event) { e.SenderID = "bot-self"; e.SenderType = "app" }, bridge.IgnoredSelf},
		{"no mention", func(e *bridge.Event) { e.Mentions = nil; e.Content = "@bot-self" }, bridge.IgnoredMention},
		{"all", func(e *bridge.Event) { e.Mentions = []string{"all"} }, bridge.IgnoredMention},
		{"all mixed", func(e *bridge.Event) { e.Mentions = []string{"@all", "bot-self"} }, bridge.IgnoredMention},
		{"unknown bot", func(e *bridge.Event) { e.SenderID = "bot-unknown"; e.SenderType = "app" }, bridge.IgnoredIdentity},
		{"unknown human", func(e *bridge.Event) { e.SenderID = "user-unknown" }, bridge.IgnoredIdentity},
		{"spoof role", func(e *bridge.Event) { e.SenderID = "bot-peer" }, bridge.IgnoredIdentity},
		{"invalid type", func(e *bridge.Event) { e.SenderType = "other" }, bridge.IgnoredIdentity},
		{"missing id", func(e *bridge.Event) { e.MessageID = "" }, bridge.IgnoredInvalid},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := event(fmt.Sprint(i), "topic", "user")
			tc.change(&e)
			handle(t, b, e, tc.want)
		})
	}
	if err := cfg.Update(func(c *config.Config) error { c.Listening = false; return nil }); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("muted", "topic", "user"), bridge.IgnoredMode)
	if err := cfg.Update(func(c *config.Config) error { c.Listening = true; c.Mode = config.ModeMCPOnly; return nil }); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("mcp-only", "topic", "user"), bridge.IgnoredMode)
	if err := cfg.Update(func(c *config.Config) error { c.Mode = config.ModeFull; return nil }); err != nil {
		t.Fatal(err)
	}
	if runner.calls.Load() != 0 || len(messenger.sent()) != 0 {
		t.Fatal("噪声触发执行或发送")
	}
	if items, err := db.ListThreads(context.Background(), store.TopicFilter{}); err != nil || len(items) != 0 {
		t.Fatalf("噪声创建话题: %v, %v", items, err)
	}

	e := event("once", "topic", "user")
	handle(t, b, e, bridge.Accepted)
	handle(t, b, e, bridge.IgnoredDuplicate)
	idle(t, b)
	if runner.calls.Load() != 1 || len(messenger.sent()) != 1 {
		t.Fatal("未严格去重")
	}
	if b.NoiseCount() != uint64(len(cases)+3) {
		t.Fatalf("noise=%d", b.NoiseCount())
	}
	if got := thread(t, db, "topic"); got.T3ThreadID != "local-topic" || got.Status != store.StatusActive {
		t.Fatalf("话题状态: %+v", got)
	}
	if got := messages(t, db, "topic"); len(got) != 2 || got[0].FeishuMsgID != "once" || got[1].FeishuMsgID != "fake-sent-1" {
		t.Fatalf("消息明细: %+v", got)
	}
	for _, change := range []func(*bridge.Event){func(e *bridge.Event) { e.ChatID = "other-group" }, func(e *bridge.Event) { e.RootMessageID = "wrong-root" }} {
		conflict := event("conflict", "topic", "user")
		change(&conflict)
		handle(t, b, conflict, bridge.IgnoredInvalid)
	}
	// 重建引擎后仍从 SQLite 去重，确认不依赖内存集合。
	if err := b.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	other := bridge.New(cfg, db, bridge.Options{Runner: runner})
	defer other.Close(context.Background())
	handle(t, other, e, bridge.IgnoredDuplicate)
	if runner.calls.Load() != 1 {
		t.Fatal("重新启动后重复执行")
	}
	if _, err := b.Handle(context.Background(), event("closed", "topic", "user")); !errors.Is(err, bridge.ErrClosed) {
		t.Fatalf("关闭后 Handle: %v", err)
	}
}

// TestConcurrentDedup 验证同一消息并发重推时也只出现一次执行及一次外发。
func TestConcurrentDedup(t *testing.T) {
	runner, messenger := safeRunner(), &fakeMessenger{}
	b, _, db := fixture(t, bridge.Options{Runner: runner, Messenger: messenger, ApproveReply: approve})
	var wg sync.WaitGroup
	var accepted, duplicates atomic.Int32
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := b.Handle(context.Background(), event("same", "topic", "user"))
			if err != nil {
				t.Error(err)
				return
			}
			switch got {
			case bridge.Accepted:
				accepted.Add(1)
			case bridge.IgnoredDuplicate:
				duplicates.Add(1)
			default:
				t.Errorf("unexpected disposition: %s", got)
			}
		}()
	}
	wg.Wait()
	idle(t, b)
	if accepted.Load() != 1 || duplicates.Load() != 15 || runner.calls.Load() != 1 || len(messenger.sent()) != 1 || len(messages(t, db, "topic")) != 2 {
		t.Fatalf("并发去重失败: accepted=%d duplicates=%d runs=%d sends=%d", accepted.Load(), duplicates.Load(), runner.calls.Load(), len(messenger.sent()))
	}
}

// TestSerialAndParallel 确认同话题严格串行，而另一话题不等待阻塞的任务。
func TestSerialAndParallel(t *testing.T) {
	runner := safeRunner()
	started := make(chan string, 3)
	release := make(chan struct{})
	var activeA atomic.Int32
	var overlap atomic.Bool
	runner.run = func(ctx context.Context, req bridge.TurnRequest) (bridge.TurnResponse, error) {
		if req.Event.ThreadID == "a" {
			if activeA.Add(1) > 1 {
				overlap.Store(true)
			}
			defer activeA.Add(-1)
		}
		started <- req.Event.MessageID
		if req.Event.MessageID == "a1" {
			select {
			case <-release:
			case <-ctx.Done():
				return bridge.TurnResponse{}, ctx.Err()
			}
		}
		return bridge.TurnResponse{Content: "固定答复"}, nil
	}
	b, _, db := fixture(t, bridge.Options{Runner: runner})
	handle(t, b, event("a1", "a", "user"), bridge.Accepted)
	if got := receive(t, started); got != "a1" {
		t.Fatal(got)
	}
	handle(t, b, event("a2", "a", "user"), bridge.Accepted)
	handle(t, b, event("b1", "b", "user"), bridge.Accepted)
	if got := receive(t, started); got != "b1" {
		t.Fatalf("话题隔离失败: %s", got)
	}
	close(release)
	if got := receive(t, started); got != "a2" {
		t.Fatal(got)
	}
	idle(t, b)
	if overlap.Load() {
		t.Fatal("同话题执行重叠")
	}
	if got := messages(t, db, "a"); len(got) != 4 || got[0].FeishuMsgID != "a1" || got[2].FeishuMsgID != "a2" {
		t.Fatalf("FIFO 顺序: %+v", got)
	}
}

// TestTurnsPauseAndHumanReset 验证护栏仅触发一次、人工插话重置以及暂停的优先级。
func TestTurnsPauseAndHumanReset(t *testing.T) {
	runner, messenger := safeRunner(), &fakeMessenger{}
	b, _, db := fixture(t, bridge.Options{Runner: runner, Messenger: messenger, ApproveReply: approve})
	for i := 1; i <= 4; i++ {
		handle(t, b, event(fmt.Sprint(i), "topic", "app"), bridge.Accepted)
	}
	idle(t, b)
	if got := thread(t, db, "topic"); got.Status != store.StatusEscalated || got.ConsecutiveBotTurns != 2 {
		t.Fatalf("护栏状态: %+v", got)
	}
	if runner.calls.Load() != 2 {
		t.Fatalf("超出轮次: %d", runner.calls.Load())
	}
	sent := messenger.sent()
	if len(sent) != 3 || !sent[2].Guard || len(sent[2].MentionUserIDs) != 2 || sent[2].MentionUserIDs[0] != "user-self" || sent[2].MentionUserIDs[1] != "user-peer" {
		t.Fatalf("拍板消息: %+v", sent)
	}
	handle(t, b, event("human", "topic", "user"), bridge.Accepted)
	handle(t, b, event("peer", "topic", "app"), bridge.Accepted)
	idle(t, b)
	if got := thread(t, db, "topic"); got.Status != store.StatusActive || got.ConsecutiveBotTurns != 1 {
		t.Fatalf("人工重置失败: %+v", got)
	}
	if runner.calls.Load() != 4 {
		t.Fatal("未恢复执行")
	}
	if err := b.SetPaused(context.Background(), "topic", true); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("paused-bot", "topic", "app"), bridge.Accepted)
	handle(t, b, event("paused-human", "topic", "user"), bridge.Accepted)
	idle(t, b)
	if got := thread(t, db, "topic"); got.Status != store.StatusPaused || got.ConsecutiveBotTurns != 0 {
		t.Fatalf("暂停被消息解除: %+v", got)
	}
	if runner.calls.Load() != 4 || len(messenger.sent()) != 5 {
		t.Fatal("暂停时执行或发送")
	}
	if err := b.SetPaused(context.Background(), "topic", false); err != nil {
		t.Fatal(err)
	}
	handle(t, b, event("resume", "topic", "app"), bridge.Accepted)
	idle(t, b)
	if runner.calls.Load() != 5 {
		t.Fatal("手动恢复后没有执行")
	}
	if err := b.ResetTurns(context.Background(), "topic"); err != nil {
		t.Fatal(err)
	}
	if got := thread(t, db, "topic"); got.Status != store.StatusActive || got.ConsecutiveBotTurns != 0 {
		t.Fatalf("手动重置: %+v", got)
	}
}

// TestHumanInterjectionWithoutMention 验证已有话题内人类插话重置轮次，但不会触发 Agent。
func TestHumanInterjectionWithoutMention(t *testing.T) {
	r := safeRunner()
	b, _, db := fixture(t, bridge.Options{Runner: r})
	handle(t, b, event("bot1", "topic", "app"), bridge.Accepted)
	idle(t, b)
	if thread(t, db, "topic").ConsecutiveBotTurns != 1 {
		t.Fatal("bot turn not recorded")
	}
	e := event("human1", "topic", "user")
	e.Mentions = nil
	handle(t, b, e, bridge.Accepted)
	idle(t, b)
	if thread(t, db, "topic").ConsecutiveBotTurns != 0 || r.calls.Load() != 1 {
		t.Fatal("human interjection did not reset or triggered extra turn")
	}
}

// TestLateThreadID 飞书首次回复后才分配话题 ID，后续提问必须沿用根消息的队列和记录。
func TestLateThreadID(t *testing.T) {
	b, _, db := fixture(t, bridge.Options{Runner: safeRunner(), Messenger: &fakeMessenger{}, ApproveReply: approve})
	first := event("om_root", "", "user")
	first.RootMessageID = first.MessageID
	handle(t, b, first, bridge.Accepted)
	idle(t, b)
	follow := event("om_follow", "omt_new", "user")
	follow.RootMessageID = first.MessageID
	handle(t, b, follow, bridge.Accepted)
	idle(t, b)
	if _, err := db.GetThread(t.Context(), follow.ThreadID); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("追问被拆为新话题")
	}
	if len(messages(t, db, first.MessageID)) != 4 {
		t.Fatal("根话题未保留两轮问答")
	}
	follow.ChatID = "other-group"
	follow.MessageID = "om_other"
	handle(t, b, follow, bridge.IgnoredInvalid)
}
