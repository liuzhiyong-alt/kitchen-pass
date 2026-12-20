package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// routingPeer 是隔离的 T3 协议对端，仅控制 A 的阻塞点，不参与话题路由。
type routingPeer struct {
	t            *testing.T
	handoff      bool
	rejectWorker bool
	start        chan string
	gate         chan struct{}
	mu           sync.Mutex
	runs         map[string]string
}

// ServeHTTP 记录真实适配器派发的目标，并让子任务消息晚于本轮结果，验证不会串话。
func (p *routingPeer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var q struct {
		ID     int
		Method string
		Params struct {
			Name      string
			Arguments map[string]any
		}
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		p.t.Error(err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	var out any
	switch q.Method {
	case "initialize":
		out = json.RawMessage(`{"protocolVersion":"2025-06-18","serverInfo":{"name":"T3 Code","version":"0.1.0"},"capabilities":{"tools":{}}}`)
	case "notifications/initialized":
		w.WriteHeader(202)
		return
	case "tools/call":
		out = map[string]any{"structuredContent": p.tool(r.Context(), q.Params.Name, q.Params.Arguments)}
	default:
		p.t.Error(q.Method)
	}
	json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": q.ID, "result": out})
}

// tool 让主控只移交 A 的第一条消息，其他任务直接回复。
func (p *routingPeer) tool(ctx context.Context, name string, a map[string]any) any {
	id, _ := a["threadId"].(string)
	switch name {
	case "t3_project_read":
		return map[string]any{"id": "p"}
	case "t3_thread_send", "t3_thread_launch":
		key := a["clientRequestId"].(string)
		run := key[strings.LastIndex(key, ":")+1:]
		if id == "" {
			id = "worker-" + run
			if a["projectId"] != "p" || a["runtimeMode"] != "approval-required" {
				p.t.Error("项目或权限异常")
			}
			if p.handoff {
				selection, _ := a["modelSelection"].(map[string]any)
				if selection["instanceId"] != "provider" || selection["model"] != "model" {
					p.t.Error("未继承主控模型")
				}
			}
			if p.handoff && (!strings.Contains(a["message"].(string), "A1") || key == "kp::A1") {
				p.t.Error("移交丢失原问题或复用主控请求编号")
			}
		}
		p.mu.Lock()
		p.runs[id] = run
		p.mu.Unlock()
		p.start <- run + ":" + id
		return map[string]any{"threadId": id, "runId": run}
	case "t3_thread_wait":
		if a["runId"] == "A1" && (!p.handoff || id != "main") {
			select {
			case <-p.gate:
			case <-ctx.Done():
			}
		}
		return map[string]any{"threadId": id, "runId": a["runId"], "status": "completed"}
	case "t3_thread_read":
		p.mu.Lock()
		run := p.runs[id]
		p.mu.Unlock()
		text := "own-" + run
		if (p.handoff && id == "main" && run == "A1") || (p.rejectWorker && id != "main") {
			text = "【移交】"
		}
		return map[string]any{"thread": map[string]any{"threadId": id, "projectId": "p", "providerInstanceId": "provider", "model": "model", "runtimeMode": "approval-required"}, "items": []any{
			map[string]string{"type": "assistant_message", "sourceThreadId": id, "runId": run, "text": text},
			map[string]string{"type": "assistant_message", "sourceThreadId": "child", "runId": run, "text": "wrong"}}}
	}
	p.t.Error(name)
	return nil
}

// routingEngine 让飞书事件经真实 SQLite、队列、执行适配器生成本机草稿，不配置发送器。
func routingEngine(t *testing.T, mode string) (*bridge.Bridge, *store.Store, *routingPeer) {
	t.Helper()
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", "test-only")
	peer := &routingPeer{t: t, handoff: mode == "handoff", gate: make(chan struct{}), start: make(chan string, 8), runs: map[string]string{}}
	srv := httptest.NewServer(peer)
	t.Cleanup(srv.Close)
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if peer.handoff {
		mode = "continue"
	}
	p := config.Processing{Enabled: true, Strategy: mode, ProjectID: "p", Workspace: "root"}
	if p.Fixed() {
		p.ThreadID = "main"
		p.RuntimeMode = "approval-required"
	}
	p.Handoff = peer.handoff
	if err = cfg.Update(func(c *config.Config) error {
		c.Runner.T3Origin = srv.URL
		c.Processing = p
		c.Guard.SystemPrompt = ""
		c.Feishu.BotOpenID = "self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "g", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "u", Name: "B", BotOpenID: "peer"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	engine := bridge.New(cfg, db, bridge.Options{Runner: NewServices(t.Context(), cfg, gui.NewEvents(), false)})
	t.Cleanup(func() { engine.Close(context.Background()) })
	return engine, db, peer
}

// TestTopicRouting 验证 A 阻塞时 B 的执行时机、A 追问归属及实际草稿，固定会话始终串行。
func TestTopicRouting(t *testing.T) {
	for _, mode := range []string{"topic", "new", "continue", "fresh", "handoff"} {
		t.Run(mode, func(t *testing.T) {
			engine, db, p := routingEngine(t, mode)
			ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
			defer cancel()
			send := func(key string) {
				id := key[:1]
				e := bridge.Event{MessageID: key, ThreadID: id, RootMessageID: id, ChatID: "g", SenderID: "peer", SenderType: "app", Mentions: []string{"self"}, Content: key, Timestamp: time.Now().UnixMilli()}
				if d, err := engine.Handle(ctx, e); err != nil || d != bridge.Accepted {
					t.Fatal(d, err)
				}
			}
			expect := func(want string) {
				t.Helper()
				select {
				case got := <-p.start:
					if got != want {
						t.Fatalf("期望 %s 实际 %s", want, got)
					}
				case <-time.After(2 * time.Second):
					t.Fatal("未投递", want)
				}
			}
			shared := mode == "continue" || mode == "fresh"
			send("A1")
			if shared || p.handoff {
				expect("A1:main")
			}
			if !shared {
				expect("A1:worker-A1")
			}
			send("A2")
			send("B1")
			if shared {
				select {
				case got := <-p.start:
					t.Fatal("固定会话并发", got)
				case <-time.After(120 * time.Millisecond):
				}
			} else {
				if p.handoff {
					expect("B1:main")
				} else {
					expect("B1:worker-B1")
				}
				// 必须收到 B 的最终草稿才释放 A，不能仅凭启动顺序判定并行。
				for {
					ms, _ := db.ListTopicMessages(ctx, "B", 0)
					if len(ms) == 2 && ms[1].Content == "[未发送] own-B1" {
						break
					}
					select {
					case <-ctx.Done():
						t.Fatal("B 未先完成")
					case <-time.After(5 * time.Millisecond):
					}
				}
			}
			close(p.gate)
			if err := engine.WaitIdle(ctx); err != nil {
				t.Fatal(err)
			}
			for id, n := range map[string]int{"A": 2, "B": 1} {
				ms, err := db.ListTopicMessages(ctx, id, 0)
				if err != nil || len(ms) != 2*n {
					t.Fatalf("话题 %s 记录异常 %+v %v", id, ms, err)
				}
				for i := 1; i <= n; i++ {
					if ms[2*i-1].Content != fmt.Sprintf("[未发送] own-%s%d", id, i) {
						t.Fatal("串话或泄漏移交指令", ms)
					}
				}
			}
			want := "worker-A1"
			if shared {
				want = "main"
			} else if mode == "new" {
				want = "worker-A2"
			}
			got, err := db.GetThread(ctx, "A")
			if err != nil || got.T3ThreadID != want {
				t.Fatal("追问未进入预期会话", got.T3ThreadID, want)
			}
		})
	}
}

// TestHandoffRestrictions 验证错误策略、改权及执行会话再次移交均被拒绝。
func TestHandoffRestrictions(t *testing.T) {
	p := config.Processing{Handoff: true, ProjectID: "p", ThreadID: "main", RuntimeMode: "approval-required", Strategy: "continue"}
	for _, mode := range []string{"topic", "new", "fresh", "continue"} {
		p.Strategy = mode
		if mode == "continue" {
			p.RuntimeMode = "full-access"
		}
		if p.Validate() == nil {
			t.Fatal("接受非法移交", mode)
		}
	}
	engine, db, peer := routingEngine(t, "handoff")
	close(peer.gate)
	peer.rejectWorker = true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, id := range []string{"A1", "A2"} {
		e := bridge.Event{MessageID: id, ThreadID: "A", RootMessageID: "A", ChatID: "g", SenderID: "peer", SenderType: "app", Mentions: []string{"self"}, Content: id, Timestamp: time.Now().UnixMilli()}
		if d, err := engine.Handle(ctx, e); err != nil || d != bridge.Accepted {
			t.Fatal(d, err)
		}
		if err := engine.WaitIdle(ctx); err != nil {
			t.Fatal(err)
		}
		ms, err := db.ListTopicMessages(ctx, "A", 0)
		if err != nil || len(ms) == 0 || ms[len(ms)-1].Role != store.RoleGuard || !strings.Contains(ms[len(ms)-1].Content, "不能再次移交") {
			t.Fatal("未拦截递归移交", id, err)
		}
	}
	if len(peer.start) != 3 {
		t.Fatal("不应再次启动新会话")
	}
}
