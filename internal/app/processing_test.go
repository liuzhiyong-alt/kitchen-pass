package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestEventPrompt 验证用户留空、变量单次替换及历史范围。
func TestEventPrompt(t *testing.T) {
	turn := bridge.TurnRequest{Event: bridge.Event{MessageID: "2", Content: "{{sender}}"}, History: []store.TopicMessage{{FeishuMsgID: "1", Content: "上文", SenderName: "甲"}, {FeishuMsgID: "2", Content: "{{sender}}", SenderName: "乙"}}}
	if got := eventPrompt(turn); got != "{{sender}}" {
		t.Fatal(got)
	}
	turn.AdditionalGuidance = "{{history}} - {{sender}}"
	if got := eventPrompt(turn); got != "甲：上文 - 乙\n\n{{sender}}" {
		t.Fatal(got)
	}
	turn.AdditionalGuidance = "提问 {{message}}"
	if got := eventPrompt(turn); got != "提问 {{sender}}" {
		t.Fatal(got)
	}
}

// TestIsolatedBridge 只在显式指定的临时 T3 实例运行，不创建飞书客户端。
// 从桥接层注入测试事件，检查真实的 T3 会话、SQLite 关联、重启与未发送草稿。
func TestIsolatedBridge(t *testing.T) {
	origin := os.Getenv("KP_TEST_T3_ORIGIN")
	if origin == "" {
		t.Skip("未指定隔离 T3 实例")
	}
	token, project := os.Getenv("KP_TEST_T3_TOKEN"), os.Getenv("KP_TEST_T3_PROJECT")
	if token == "" || project == "" {
		t.Fatal("缺少隔离凭证或项目")
	}
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", token)
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	p := config.Processing{Enabled: true, Strategy: "topic", ProjectID: project, Workspace: "root", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL")}
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = origin
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
		c.Guard.SystemPrompt = ""
		c.Processing = p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var first, prev string
	for i, strategy := range []string{"topic", "topic", "continue", "fresh", "new", "new"} {
		p.Strategy = strategy
		topic := "topic"
		if p.Fixed() {
			p.ThreadID = first
			p.RuntimeMode = "approval-required"
			topic = strategy
		} else {
			p.ThreadID = ""
			p.RuntimeMode = ""
		}
		if strategy == "new" {
			topic = "new"
		}
		if err = cfg.Update(func(c *config.Config) error { c.Processing = p; return nil }); err != nil {
			t.Fatal(err)
		}
		got := exerciseEvent(t, dir, topic)
		if i == 0 {
			first = got
		}
		if i < 4 && got != first || i >= 4 && (got == first || got == prev) {
			t.Fatalf("第 %d 轮策略 %s 会话不匹配", i, strategy)
		}
		prev = got
		t.Log("会话策略验证通过", strategy)
	}
}

// TestIsolatedHandoff 在隔离 T3 创建主控，验证两次移交及数据库重开后的追问归属。
func TestIsolatedHandoff(t *testing.T) {
	origin, project := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_PROJECT")
	if origin == "" || project == "" {
		t.Skip("未指定隔离 T3 项目")
	}
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", os.Getenv("KP_TEST_T3_TOKEN"))
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = origin
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
		c.Guard.SystemPrompt = ""
		c.Processing = config.Processing{Enabled: true, Strategy: "topic", ProjectID: project, Workspace: "root", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL")}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	main := exerciseEvent(t, dir, "main")
	if err = cfg.Update(func(c *config.Config) error {
		c.Processing = config.Processing{Enabled: true, Strategy: "continue", ProjectID: project, ThreadID: main, RuntimeMode: "approval-required", Handoff: true}
		c.Guard.SystemPrompt = "如果你是本机主控，本次必须只输出【移交】。如果你是独立执行会话，请直接按以下要求回答。禁止工具调用。\n{{message}}"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	a := exerciseQuestion(t, dir, "a", "只回复 KP_BLUE_457，记住这个代号。", "KP_BLUE_457")
	b := exerciseQuestion(t, dir, "b", "只回复 KP_RED_821，记住这个代号。", "KP_RED_821")
	if a == b || a == main || b == main {
		t.Fatal("未分配两个独立执行会话")
	}
	for topic, owner := range map[string]string{"a": a, "b": b} {
		if exerciseQuestion(t, dir, topic, "只回复上一轮代号。", map[string]string{"a": "KP_BLUE_457", "b": "KP_RED_821"}[topic]) != owner {
			t.Fatal("追问未交给原执行会话")
		}
		t.Log("追问归属及独立上下文正确", topic)
	}
	// 第三个话题携带独立色块，题面和共用模板均不提供答案。
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			img.SetRGBA(x, y, color.RGBA{G: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	c := cfg.Snapshot()
	moved := false
	req := bridge.TurnRequest{Processing: c.Processing, AdditionalGuidance: c.Guard.SystemPrompt,
		Event:           bridge.Event{MessageID: rand.Text(), ThreadID: "c", RootMessageID: "c", ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}, Content: "只回复图片主要颜色的英文单词，大写，不用工具。", Timestamp: time.Now().UnixMilli()},
		ExternalHistory: []bridge.HistoryItem{{Image: buf.Bytes()}}, BeginHandoff: func() error { moved = true; return nil }}
	result, err := NewServices(ctx, cfg, gui.NewEvents(), false).RunTurn(ctx, req)
	if err != nil || !moved || result.LocalThreadID == main || strings.TrimSpace(result.Content) != "GREEN" {
		t.Fatal("图片移交或识别失败", moved, err)
	}
	t.Log("主控和独立会话均接收图片，移交后识别正确")
}

// exerciseEvent 验证基础回显。
func exerciseEvent(t *testing.T, dir, topic string) string {
	t.Helper()
	return exerciseQuestion(t, dir, topic, "Reply exactly KP_BRIDGE without tools.", "KP_BRIDGE")
}

// exerciseQuestion 每轮重新打开数据库，避免进程缓存掩盖映射丢失。
func exerciseQuestion(t *testing.T, dir, topic, question, expected string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	engine := bridge.New(cfg, db, bridge.Options{Runner: NewServices(ctx, cfg, gui.NewEvents(), false)})
	defer engine.Close(ctx)
	e := bridge.Event{MessageID: rand.Text(), ThreadID: topic, RootMessageID: topic, ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}, Content: question, Timestamp: time.Now().UnixMilli()}
	if d, err := engine.Handle(ctx, e); err != nil || d != bridge.Accepted {
		t.Fatal(d, err)
	}
	if d, err := engine.Handle(ctx, e); err != nil || d != bridge.IgnoredDuplicate {
		t.Fatal(d, err)
	}
	if err = engine.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	record, err := db.GetThread(ctx, topic)
	if err != nil {
		t.Fatal(err)
	}
	messages, err := db.ListTopicMessages(ctx, topic, 0)
	if err != nil || len(messages) < 2 {
		t.Fatal("没有回复记录", err)
	}
	last := messages[len(messages)-1]
	if record.T3RunID == "" || record.T3ThreadID == "" || record.T3Binding == "" || last.FeishuMsgID != "" || strings.TrimSpace(last.Content) != "[未发送] "+expected {
		if last.Role == store.RoleGuard {
			t.Fatal(last.Content)
		}
		t.Fatal("本轮没有匹配的未发送草稿或会话关联")
	}
	return record.T3ThreadID
}

// TestIsolatedApprovalRestart 仅在显式指定的临时仓库测试。需在独立 T3 审核创建空文件的请求。
func TestIsolatedApprovalRestart(t *testing.T) {
	if os.Getenv("KP_TEST_APPROVAL") != "1" {
		t.Skip("仅限专用审批测试实例")
	}
	origin, token, project := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_TOKEN"), os.Getenv("KP_TEST_T3_PROJECT")
	if origin == "" || token == "" || project == "" {
		t.Fatal("隔离环境参数不完整")
	}
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", token)
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = origin
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
		c.Guard.SystemPrompt = ""
		c.Processing = config.Processing{Enabled: true, Strategy: "topic", ProjectID: project, Workspace: "root", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL")}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	e := bridge.Event{MessageID: rand.Text(), ThreadID: "topic", RootMessageID: "topic", ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}, Content: "KP restart test. Run only the command touch kp-restart-ok in this temporary repository. Ask for native command approval if required. After success reply exactly KP_RESUMED.", Timestamp: time.Now().UnixMilli()}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	b := bridge.New(cfg, db, bridge.Options{Runner: NewServices(ctx, cfg, gui.NewEvents(), false)})
	if d, err := b.Handle(ctx, e); err != nil || d != bridge.Accepted {
		t.Fatal(d, err)
	}
	var original store.ThreadMapping
	for {
		original, err = db.GetThread(ctx, e.ThreadID)
		if err == nil && original.Status == store.StatusT3Waiting {
			break
		}
		if ctx.Err() != nil || b.ActiveCount() == 0 {
			t.Fatal("未触发待审批状态", err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err = b.Close(ctx); err != nil {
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
	b = bridge.New(cfg, db, bridge.Options{Runner: NewServices(ctx, cfg, gui.NewEvents(), false)})
	defer b.Close(ctx)
	if err = b.RestorePending(ctx); err != nil {
		t.Fatal(err)
	}
	if b.ActiveCount() != 1 {
		t.Fatal("未恢复原轮")
	}
	t.Log("重开数据库后已自动续取，请在隔离 T3 确认")
	if err = b.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	final, err := db.GetThread(ctx, e.ThreadID)
	if err != nil || final.T3Pending != "" || final.T3RunID != original.T3RunID || final.T3ThreadID != original.T3ThreadID || final.Status != store.StatusActive {
		t.Fatal("恢复后的线程或状态错误", err, final.Status)
	}
	messages, err := db.ListTopicMessages(ctx, e.ThreadID, 0)
	if err != nil || len(messages) != 2 || messages[1].Content != "[未发送] KP_RESUMED" {
		t.Fatal("未得到唯一测试草稿", err, len(messages))
	}
}

// TestIsolatedSharedQueue 验证两个独立话题共享固定会话时，原轮回显不会写错话题。
func TestIsolatedSharedQueue(t *testing.T) {
	target := os.Getenv("KP_TEST_QUEUE_THREAD")
	if target == "" {
		t.Skip("仅限临时会话")
	}
	origin, token, project := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_TOKEN"), os.Getenv("KP_TEST_T3_PROJECT")
	if origin == "" || token == "" || project == "" {
		t.Fatal("缺少临时参数")
	}
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", token)
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = origin
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
		c.Guard.SystemPrompt = ""
		c.Processing = config.Processing{Enabled: true, Strategy: "fresh", ProjectID: project, ThreadID: target, RuntimeMode: "approval-required"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	engine := bridge.New(cfg, db, bridge.Options{Runner: NewServices(ctx, cfg, gui.NewEvents(), false)})
	defer engine.Close(ctx)
	for _, k := range []string{"A", "B", "A"} {
		e := bridge.Event{MessageID: rand.Text(), ThreadID: k, RootMessageID: k, ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}, Content: "Reply exactly KP_" + k + " without tools.", Timestamp: time.Now().UnixMilli()}
		if d, err := engine.Handle(ctx, e); err != nil || d != bridge.Accepted {
			t.Fatal(d, err)
		}
	}
	if err = engine.WaitIdle(ctx); err != nil {
		t.Fatal(err)
	}
	var last string
	for k, count := range map[string]int{"A": 4, "B": 2} {
		topic, err := db.GetThread(ctx, k)
		if err != nil || topic.T3ThreadID != target || topic.T3RunID == "" || topic.T3RunID == last {
			t.Fatal("话题未关联正确轮次", err)
		}
		last = topic.T3RunID
		log, err := db.ListTopicMessages(ctx, k, 0)
		if err != nil || len(log) != count {
			t.Fatal("记录数不匹配", err)
		}
		for i := 1; i < count; i += 2 {
			if log[i].Content != "[未发送] KP_"+k {
				t.Fatal("回复与原始提问不匹配")
			}
		}
	}
}

// TestResumeAvailability 验证重连只针对瞬时故障，撤销授权后必须停止，且不再尝试建立连接。
func TestResumeAvailability(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer server.Close()
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", "test")
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := config.Processing{Enabled: true, Strategy: "fresh", ProjectID: "p", ThreadID: "t", RuntimeMode: "approval-required"}
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = server.URL
		c.Processing = p
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	svc := NewServices(ctx, cfg, gui.NewEvents(), false)
	req := bridge.TurnRequest{Processing: p, ResumeRunID: "r", Topic: store.ThreadMapping{T3ThreadID: "t", T3Binding: runner.BindingKey("", server.URL, p)}, Event: bridge.Event{MessageID: "msg", ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}}}
	if _, err = svc.RunTurn(ctx, req); err == nil || !strings.Contains(err.Error(), "403") || calls.Load() != 2 {
		t.Fatal(err, calls.Load())
	}
	// 已经入队的请求不能沿用旧的成员授权。
	if err = cfg.Update(func(c *config.Config) error { c.Feishu.Colleagues = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	req.ResumeRunID = ""
	if _, err = svc.RunTurn(ctx, req); err == nil || calls.Load() != 2 {
		t.Fatal("撤权后仍有连接", err)
	}
}
