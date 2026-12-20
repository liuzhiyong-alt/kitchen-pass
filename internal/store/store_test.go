package store_test

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestStorePersistence 验证四表读写、查询排序、状态变更与数据库重开。
func TestStorePersistence(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "含空格 #目录")
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := store.ThreadMapping{FeishuThreadID: "a", ChatID: "g1", ChatName: "开发", RootMessageID: "root1", TopicTitle: "需求 100%", ParticipantsSummary: "同事", ConsecutiveBotTurns: 4, LastDurationMS: 200, Status: store.StatusEscalated, CreatedAt: 10, UpdatedAt: 20}
	b := store.ThreadMapping{FeishuThreadID: "b", ChatID: "g2", RootMessageID: "root2", TopicTitle: "测试", ConsecutiveBotTurns: 1, LastDurationMS: 400}
	for _, item := range []store.ThreadMapping{a, b} {
		if err := s.UpsertThread(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.SetPaused(ctx, "a", true); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetThread(ctx, "a")
	if err != nil || got.Status != store.StatusPaused || got.ConsecutiveBotTurns != 4 {
		t.Fatalf("paused: %+v %v", got, err)
	}
	if err := s.ResetTurns(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	got, err = s.GetThread(ctx, "a")
	if err != nil || got.Status != store.StatusActive || got.ConsecutiveBotTurns != 0 {
		t.Fatalf("reset: %+v %v", got, err)
	}
	got.T3ThreadID = "t3_a"
	got.CreatedAt = 99
	if err := s.UpsertThread(ctx, got); err != nil {
		t.Fatal(err)
	}
	for _, filter := range []store.TopicFilter{{Status: "active", Group: "g1", Q: "100%"}, {Q: "同事"}} {
		list, err := s.ListThreads(ctx, filter)
		if err != nil || len(list) != 1 || list[0].FeishuThreadID != "a" {
			t.Fatalf("filter: %+v %v", list, err)
		}
	}
	for _, filter := range []store.TopicFilter{{Sort: "turns", Dir: "desc"}, {Sort: "duration", Dir: "desc"}} {
		list, err := s.ListThreads(ctx, filter)
		if err != nil || len(list) != 2 || list[0].FeishuThreadID != "b" {
			t.Fatalf("sort: %+v %v", list, err)
		}
	}
	m := store.ProcessedMessage{MessageID: "msg1", FeishuThreadID: "a", SenderType: "user", SenderID: "ou_peer", ProcessedAt: 12}
	inserted, err := s.MarkProcessed(ctx, m)
	if err != nil || !inserted {
		t.Fatalf("mark: %v %v", inserted, err)
	}
	for _, role := range []string{store.RolePeerHuman, store.RoleSelfAI, store.RoleGuard} {
		if _, err := s.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "a", Role: role, Content: role}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "b", Role: store.RolePeerAI}); err != nil {
		t.Fatal(err)
	}
	for _, log := range []store.MCPCallLog{{ToolName: "old", CreatedAt: 1}, {ToolName: "new", StatusCode: 200, DurationMS: 12, CreatedAt: 2}} {
		if _, err := s.AppendMCPCallLog(ctx, log); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "kitchen-pass.db"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("db permissions: %v", info.Mode())
	}
	s, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err = s.GetThread(ctx, "a")
	if err != nil || got.CreatedAt != 10 || got.T3ThreadID != "t3_a" {
		t.Fatalf("reopened mapping: %+v %v", got, err)
	}
	inserted, err = s.MarkProcessed(ctx, m)
	if err != nil || inserted {
		t.Fatalf("duplicate: %v %v", inserted, err)
	}
	recorded, err := s.GetProcessedMessage(ctx, "msg1")
	if err != nil || recorded != m {
		t.Fatalf("processed: %+v %v", recorded, err)
	}
	messages, err := s.ListTopicMessages(ctx, "a", 2)
	if err != nil || len(messages) != 2 || messages[0].Role != store.RoleSelfAI || messages[1].Role != store.RoleGuard {
		t.Fatalf("messages: %+v %v", messages, err)
	}
	logs, err := s.ListMCPCallLogs(ctx, 1)
	if err != nil || len(logs) != 1 || logs[0].ToolName != "new" || logs[0].ClientName != "t3-code" || logs[0].DurationMS != 12 {
		t.Fatalf("logs: %+v %v", logs, err)
	}
}

// TestConcurrentDedupAcrossConnections 验证两个连接上的重复消息只有一个成功，其他独立消息不丢失。
func TestConcurrentDedupAcrossConnections(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	a, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var inserted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Go(func() {
			s := a
			if i%2 == 0 {
				s = b
			}
			ok, err := s.MarkProcessed(ctx, store.ProcessedMessage{MessageID: "same", FeishuThreadID: "thread", SenderType: "app", SenderID: "bot"})
			if err != nil {
				t.Error(err)
			}
			if ok {
				inserted.Add(1)
			}
			if _, err := s.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "thread", Role: store.RolePeerAI}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := inserted.Load(); got != 1 {
		t.Fatalf("duplicate accepted %d times", got)
	}
	messages, err := a.ListTopicMessages(ctx, "thread", 0)
	if err != nil || len(messages) != 32 {
		t.Fatalf("message count: %d %v", len(messages), err)
	}
}

// TestInvalidStoreInput 验证非法状态、角色及查询参数不会写入数据。
func TestInvalidStoreInput(t *testing.T) {
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	if err := s.UpsertThread(ctx, store.ThreadMapping{FeishuThreadID: "a", ChatID: "g", RootMessageID: "r", Status: "bad"}); err == nil {
		t.Fatal("invalid status accepted")
	}
	if _, err := s.GetThread(ctx, "a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("not found: %v", err)
	}
	if err := s.ResetTurns(ctx, "a"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("reset missing: %v", err)
	}
	if _, err := s.MarkProcessed(ctx, store.ProcessedMessage{MessageID: "m", FeishuThreadID: "a", SenderType: "invalid", SenderID: "s"}); err == nil {
		t.Fatal("invalid sender accepted")
	}
	if _, err := s.GetProcessedMessage(ctx, "m"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("invalid message persisted: %v", err)
	}
	if _, err := s.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: "a", Role: "invalid"}); err == nil {
		t.Fatal("invalid role accepted")
	}
	if _, err := s.ListThreads(ctx, store.TopicFilter{Sort: "unknown"}); err == nil {
		t.Fatal("invalid sort accepted")
	}
	if _, err := s.ListTopicMessages(ctx, "a", -1); err == nil {
		t.Fatal("invalid limit accepted")
	}
	if _, err := s.AppendMCPCallLog(ctx, store.MCPCallLog{ToolName: "tool", DurationMS: -1}); err == nil {
		t.Fatal("invalid duration accepted")
	}
}

// TestClosedTopic 只有明确重开才能恢复已收敛话题。
func TestClosedTopic(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	if err = db.UpsertThread(ctx, store.ThreadMapping{FeishuThreadID: "closed", ChatID: "g", RootMessageID: "root", Status: store.StatusDone, ConsecutiveBotTurns: 2}); err != nil {
		t.Fatal(err)
	}
	if err = db.ResetTurns(ctx, "closed"); err != nil {
		t.Fatal(err)
	}
	if err = db.SetPaused(ctx, "closed", false); err == nil {
		t.Fatal("暂停接口不应重新打开已收敛话题")
	}
	got, err := db.GetThread(ctx, "closed")
	if err != nil || got.Status != store.StatusDone || got.ConsecutiveBotTurns != 0 {
		t.Fatal(got, err)
	}
	if err = db.SetDone(ctx, "closed", false); err != nil {
		t.Fatal(err)
	}
	got, err = db.GetThread(ctx, "closed")
	if err != nil || got.Status != store.StatusActive {
		t.Fatal(got, err)
	}
}

// TestInboxReopenAndRollback 直接在去重提交后关库，不启动工作队列。重开后只允许一次完整领取。
func TestInboxReopenAndRollback(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	in := store.ProcessedMessage{MessageID: "one", FeishuThreadID: "topic", SenderType: "app", SenderID: "bot", Pending: "payload"}
	if fresh, err := db.MarkProcessed(ctx, in); err != nil || !fresh {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if fresh, err := db.MarkProcessed(ctx, in); err != nil || fresh {
		t.Fatal("重推未去重", err)
	}
	topic := store.ThreadMapping{FeishuThreadID: "topic", ChatID: "group", RootMessageID: "root"}
	msg := store.TopicMessage{FeishuThreadID: "topic", FeishuMsgID: "one", Role: "invalid"}
	// 最后一步写消息失败时，领取与话题创建必须一起回滚。
	if db.StartInbox(ctx, topic, msg) == nil {
		t.Fatal("无效角色应导致回滚")
	}
	if _, err = db.GetThread(ctx, "topic"); !errors.Is(err, store.ErrNotFound) {
		t.Fatal(err)
	}
	rows, err := db.ListInbox(ctx)
	if err != nil || len(rows) != 1 || rows[0].Pending != "payload" {
		t.Fatal(rows, err)
	}
	msg.Role = store.RolePeerAI
	if err = db.StartInbox(ctx, topic, msg); err != nil {
		t.Fatal(err)
	}
	if db.StartInbox(ctx, topic, msg) == nil {
		t.Fatal("已领取的任务不能重复执行")
	}
	if rows, err = db.ListInbox(ctx); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
}

// TestLegacyFeedback 仅迁移有平台回执的末条反馈，用户重开后不能在下次启动时再次关闭。
func TestLegacyFeedback(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, id := range []string{"peer", "self", "draft", "later", "paused", "human"} {
		topic := store.ThreadMapping{FeishuThreadID: id, RootMessageID: id, ChatID: "g", Status: store.StatusActive}
		if id == "paused" {
			topic.Status = store.StatusPaused
		}
		if err := db.UpsertThread(ctx, topic); err != nil {
			t.Fatal(err)
		}
		msg := store.TopicMessage{FeishuThreadID: id, Role: store.RoleSelfAI, Content: "【反馈】已核验", FeishuMsgID: "receipt"}
		if id == "peer" {
			msg.Role = store.RolePeerAI
		}
		if id == "draft" {
			msg.FeishuMsgID = ""
		}
		if id == "human" {
			msg.Role = store.RolePeerHuman
		}
		if _, err := db.AppendTopicMessage(ctx, msg); err != nil {
			t.Fatal(err)
		}
		if id == "later" {
			msg.Content = "【追问】再核一下"
			if _, err := db.AppendTopicMessage(ctx, msg); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// 将隔离数据库置于升级前的版本号。
	raw, err := sql.Open("sqlite", filepath.Join(dir, "kitchen-pass.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = raw.Exec("PRAGMA user_version=0"); err != nil {
		t.Fatal(err)
	}
	if err = raw.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := db.ListThreads(ctx, store.TopicFilter{Status: store.StatusDone})
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	for _, v := range rows {
		if v.FeishuThreadID != "peer" && v.FeishuThreadID != "self" {
			t.Fatal(v)
		}
	}
	if err = db.SetDone(ctx, "peer", false); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	v, err := db.GetThread(ctx, "peer")
	if err != nil || v.Status != store.StatusActive {
		t.Fatal(v, err)
	}
}

// TestFinishRetry 验证旧草稿回执只影响当前失败轮次，不能覆盖新消息或人工暂停。
func TestFinishRetry(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	for _, tc := range []struct{ id, from, content, want string }{
		{"question", store.StatusError, "【追问】还有其他条件吗", store.StatusActive},
		{"answer", store.StatusError, "【反馈】已核实", store.StatusDone},
		{"newer", store.StatusError, "【结论】已解决", store.StatusError},
		{"paused", store.StatusPaused, "【反馈】已解决", store.StatusPaused},
	} {
		topic := store.ThreadMapping{FeishuThreadID: tc.id, RootMessageID: tc.id, ChatID: "g", Status: tc.from}
		if err := db.UpsertThread(ctx, topic); err != nil {
			t.Fatal(err)
		}
		msg := store.TopicMessage{FeishuThreadID: tc.id, Role: store.RoleGuard, Content: "超时"}
		last, err := db.AppendTopicMessage(ctx, msg)
		if err != nil {
			t.Fatal(err)
		}
		if tc.id == "newer" {
			msg.Role, msg.Content = store.RolePeerHuman, "新问题"
			if _, err := db.AppendTopicMessage(ctx, msg); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.FinishRetry(ctx, tc.id, last, tc.content); err != nil {
			t.Fatal(err)
		}
		got, err := db.GetThread(ctx, tc.id)
		if err != nil || got.Status != tc.want {
			t.Fatalf("%s 期望 %s，实际 %s，错误 %v", tc.id, tc.want, got.Status, err)
		}
	}
}
