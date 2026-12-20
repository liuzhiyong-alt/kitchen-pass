package gui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestAPI 使用真实临时 SQLite 与配置目录验证五页 API 的读写契约。
func TestAPI(t *testing.T) {
	dir := t.TempDir()
	c, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := &API{Config: c, Store: s, Events: NewEvents(), Ops: Operations{ConfigChanged: func(_ context.Context, old, next config.Config) error {
		if next.MCP.Port != old.MCP.Port {
			return errors.New("port occupied")
		}
		return nil
	}}}
	h := a.Handler()
	// 所有请求经过真实本地 HTTP 边界，不读取任何用户配置。
	call := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:18900"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:50000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}
	call("GET", "/", "", 200)
	call("PUT", "/api/feishu/credentials", `{"app_id":"test","app_secret":"secret-test-only","bot_name":"test-bot"}`, 200)
	for _, path := range []string{"/api/feishu", "/api/settings", "/api/feishu/team/export"} {
		if strings.Contains(call("GET", path, "", 200), "secret-test-only") {
			t.Fatalf("secret leak: %s", path)
		}
	}
	call("PUT", "/api/feishu/credentials", `{"app_id":"another","bot_name":"test"}`, 400)
	call("POST", "/api/listen", `{"mode":"mcp-only","listening":false}`, 200)
	call("PUT", "/api/settings", `{"guard":{"max_bot_turns":6}}`, 200)
	if got := c.Snapshot(); got.Mode != "mcp-only" || got.Listening || got.Guard.MaxBotTurns != 6 || got.Guard.TimeoutSeconds != 300 {
		t.Fatalf("patch not persisted: %+v", got.Guard)
	}
	call("PUT", "/api/settings", `{"guard":{"max_bot_turns":0}}`, 400)
	call("PUT", "/api/settings", `{"guard":{"unknown":1}}`, 400)
	call("PUT", "/api/mcp/config", `{"bind":"0.0.0.0","port":18900}`, 403)
	call("PUT", "/api/mcp/config", `{"bind":"127.0.0.1","port":19900}`, 409)
	if c.Snapshot().MCP.Port != 18900 {
		t.Fatal("failed config not rolled back")
	}
	call("POST", "/api/feishu/team/import", `{"allowed_groups":[{"id":"g","name":"group","enabled":true}],"colleagues":[]}`, 200)
	call("PUT", "/api/feishu/groups/g", `{"enabled":false}`, 200)
	call("POST", "/api/feishu/team", `{"name":"成员","bot_open_id":"bot"}`, 200)
	member := c.Snapshot().Feishu.Colleagues[0]
	call("DELETE", "/api/feishu/team/"+member.ID, "", 200)
	if err := s.UpsertThread(context.Background(), store.ThreadMapping{FeishuThreadID: "t/one", ChatID: "g", RootMessageID: "root", TopicTitle: "测试", Status: store.StatusEscalated, ConsecutiveBotTurns: 4}); err != nil {
		t.Fatal(err)
	}
	var topics []store.ThreadMapping
	if err := json.Unmarshal([]byte(call("GET", "/api/topics?status=escalated", "", 200)), &topics); err != nil || len(topics) != 1 {
		t.Fatalf("topic filter %v %v", topics, err)
	}
	call("GET", "/api/topics/t%2Fone/messages", "", 200)
	call("POST", "/api/topics/t%2Fone/reset-turns", `{}`, 200)
	call("POST", "/api/topics/t%2Fone/pause", `{}`, 200)
	got, err := s.GetThread(context.Background(), "t/one")
	if err != nil || got.Status != store.StatusPaused || got.ConsecutiveBotTurns != 0 {
		t.Fatalf("topic mutation %v %v", got, err)
	}
	for _, p := range []string{"/api/overview", "/api/mcp/status", "/api/update/status"} {
		call(http.MethodGet, p, "", 200)
	}
	// 动态状态必须在筛选之前计算，等待回复与处理中互斥。
	a.Ops.Running = func() map[string]bool { return map[string]bool{"t/one": true} }
	call("POST", "/api/topics/t%2Fone/pause", `{}`, 200)
	for _, filter := range []string{"running", "active"} {
		if err := json.Unmarshal([]byte(call("GET", "/api/topics?status="+filter, "", 200)), &topics); err != nil {
			t.Fatal(err)
		}
		if filter == "running" && (len(topics) != 1 || topics[0].Status != "running") || filter == "active" && len(topics) != 0 {
			t.Fatalf("%s 筛选错误 %v", filter, topics)
		}
	}
	a.Ops.Sending = func() map[string]bool { return map[string]bool{"t/one": true} }
	if !strings.Contains(call("GET", "/api/topics?status=sending", "", 200), `"status":"sending"`) {
		t.Fatal("未显示待发送确认")
	}
	call("GET", "/api/topics?status=invalid", "", 400)
	call("POST", "/api/topics/t%2Fone/done", `{"done":true}`, 200)
	if !strings.Contains(call("GET", "/api/topics?status=done", "", 200), `"status":"done"`) {
		t.Fatal("手动完成无效")
	}
	call("POST", "/api/topics/t%2Fone/done", `{"done":false}`, 200)
	call("PUT", "/api/settings", `{"guard":{"max_bot_turns":9}}`, 200)
	if c.Snapshot().Guard.MaxBotTurns != 9 {
		t.Fatal("未保存自定义轮次")
	}
	call("PUT", "/api/settings", `{"guard":{"max_bot_turns":101}}`, 400)
	call("PUT", "/api/settings", `{"guard":{"max_bot_turns":1.5}}`, 400)
	call("POST", "/api/health/recheck", `{}`, 503)
}
