package mcpserver

import (
	"context"
	"strings"
	"testing"
)

// patchRecorder 记录通过协议边界的补丁，其他方法不应被本测试调用。
type patchRecorder struct{ AgentBackend }

// AgentConfigure 用响应验证补丁解码，并模拟原生拒绝。
func (patchRecorder) AgentConfigure(_ context.Context, p AgentPatch, apply bool) (any, error) {
	if apply {
		return nil, ErrAgentDenied
	}
	return p, nil
}

// TestAgentBoundary 通过真实 HTTP 和 SQLite 检查字段白名单、范围、拒绝与审计。
func TestAgentBoundary(t *testing.T) {
	s, db, c, _ := newFixture(t, &fakeBackend{})
	s.Agent = patchRecorder{}
	c.initialize(true)
	for _, args := range []string{
		`{}`, `{"trusted":[]}`, `{"confirmed":true}`, `{"url":"file:///tmp"}`, `{"timeout_seconds":0}`, `{"max_bot_turns":0}`, `{"max_bot_turns":101}`,
		`{"processing":{"enabled":true,"strategy":"topic","token":"private"}}`,
		`{"members":[{"name":"n","trusted":true}]}`, `{"groups":[{"id":"g"}]}`, `{"groups":[{"id":"g","enabled":null}]}`, `{"groups":[{"id":"g","enabled":true,"enabled":false}]}`,
	} {
		c.call(toolApply, args).code(t, -32602)
	}
	c.call(toolControl, `{"thread_id":"id","action":"reset"}`).code(t, -32602)
	for _, args := range []string{`{"max_bot_turns":1}`, `{"max_bot_turns":100,"groups":[{"id":"g","enabled":false}],"prompt":"private-prompt"}`} {
		r := c.call(toolPreview, args).result(t)
		if r["structuredContent"] == nil {
			t.Fatal(r)
		}
		if c.call(toolApply, args).result(t)["isError"] != true {
			t.Fatal("拒绝被误报为成功")
		}
	}
	logs, err := db.ListMCPCallLogs(t.Context(), 50)
	if err != nil || len(logs) == 0 || logs[0].StatusCode != 403 || strings.Contains(quoteJSON(logs), "private-prompt") {
		t.Fatalf("审计异常 %v %v", logs, err)
	}
}

// AgentMembers 回显精确查询条件，确保协议不会丢弃姓名。
func (patchRecorder) AgentMembers(_ context.Context, chat, name string) (any, error) {
	return map[string]string{"chat_id": chat, "name": name}, nil
}

// TestAgentImportBoundary 验证整群和指定身份共用预览入口，空选择不能扩大到全群。
func TestAgentImportBoundary(t *testing.T) {
	s, _, c, _ := newFixture(t, &fakeBackend{})
	s.Agent = patchRecorder{}
	c.initialize(true)
	matches := c.call(toolMembers, `{"chat_id":"g","name":"张三"}`).result(t)["structuredContent"].(map[string]any)
	if matches["name"] != "张三" || matches["chat_id"] != "g" {
		t.Fatal(matches)
	}
	for _, args := range []string{`{"import_members":{"chat_id":"g"}}`, `{"import_members":{"chat_id":"g","user_open_ids":["u"]}}`} {
		got := c.call(toolPreview, args).result(t)["structuredContent"]
		if quoteJSON(got) != args {
			t.Fatal(got)
		}

	}
	if got := c.call(toolApply, `{"import_members":{"chat_id":"g","revision":"`+strings.Repeat("a", 64)+`"}}`).result(t); !strings.Contains(quoteJSON(got), ErrAgentDenied.Error()) {
		t.Fatal(got)
	}
	for _, args := range []string{`{"import_members":{}}`, `{"import_members":{"chat_id":"g","user_open_ids":[]}}`, `{"import_members":{"chat_id":"g","name":"张三"}}`, `{"import_members":{"chat_id":"g","trusted":true}}`} {
		c.call(toolPreview, args).code(t, -32602)
	}
}
