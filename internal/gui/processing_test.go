package gui

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// TestProcessingDraft 验证离线预览、重启保留空模板、首次绑定与真正换应用。
func TestProcessingDraft(t *testing.T) {
	dir := t.TempDir()
	c, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := API{Config: c, Events: NewEvents(), Ops: Operations{Offline: true}}
	handler := a.Handler()
	// 通过真实管理路由检查离线时绝不发起 T3 请求。
	call := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:18900/api/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:52400"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatal(path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	draft := `{"processing":{"strategy":"fresh","project_id":"p","thread_id":"t"},"prompt":"","message":"hello"}`
	call("PUT", "processing", draft, 200)
	call("POST", "processing/test", draft, 409)
	call("POST", "t3/login", "{}", 409)
	if got := call("POST", "processing/preview", draft, 200); !strings.Contains(got, `"content":"hello"`) {
		t.Fatal(got)
	}
	call("PUT", "feishu/credentials", `{"app_id":"first","app_secret":"demo"}`, 200)
	reopened, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Snapshot(); got.Processing.ThreadID != "t" || got.Processing.Enabled || got.Guard.SystemPrompt != "" {
		t.Fatal("首次绑定破坏了草稿")
	}
	call("PUT", "feishu/credentials", `{"app_id":"second","app_secret":"demo2"}`, 200)
	if c.Snapshot().Processing.ThreadID != "" {
		t.Fatal("新应用继承了旧会话")
	}
	call("PUT", "processing", draft, 409)
	call("POST", "listen", `{"mode":"mcp-only","listening":false}`, 200)
	if a.ToggleListening(t.Context()) == nil || c.Snapshot().Mode != "mcp-only" {
		t.Fatal("仅发起模式被隐式切换")
	}
}

// TestLocalCredentialCleanup 在临时目录验证本机断开、清理和重启，不访问用户数据。
func TestLocalCredentialCleanup(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	sec := config.Secrets{AppID: "app", AppSecret: "test-secret", T3Token: "test-token", T3Origin: "http://127.0.0.1:3773", T3ExpiresAt: 1900000000}
	if err = cfg.SaveSecrets(sec); err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Listening = true
		c.Feishu.BotOpenID = "ou_bot"
		c.Processing = config.Processing{Strategy: "continue", ProjectID: "p", ThreadID: "t", Enabled: true}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	health := Health{Active: 1}
	a := API{Config: cfg, Events: NewEvents(), Ops: Operations{Health: func() Health { return health }}}
	handler := a.Handler()
	// 遍历实际管理接口，凭证原文不得出现在响应中。
	call := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, "http://127.0.0.1:18900/api/"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:42111"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		data := w.Body.String()
		if w.Code != status || strings.Contains(data, sec.AppSecret) || strings.Contains(data, sec.T3Token) {
			t.Fatalf("%s 返回状态 %d 或泄露了凭证", path, w.Code)
		}
		return data
	}
	if !strings.Contains(call("GET", "processing", "", 200), `"t3_expires_at":1900000000`) {
		t.Fatal("未返回到期时间")
	}
	const clear = "credentials/clear"
	const disconnect = `{"scope":"t3","confirmed":true}`
	call("POST", clear, disconnect, 409)
	health.Active = 0
	call("POST", clear, `{"scope":"all"}`, 400)
	if cfg.Secrets() != sec {
		t.Fatal("拒绝请求不应修改凭证")
	}
	call("POST", clear, disconnect, 200)
	s, c := cfg.Secrets(), cfg.Snapshot()
	if s.T3Token != "" || s.T3Origin != "" || s.T3ExpiresAt != 0 || s.AppSecret != sec.AppSecret || c.Processing.Enabled || !c.Listening {
		t.Fatal("断开 T3 不应影响飞书监听")
	}
	call("POST", clear, `{"scope":"all","confirmed":true}`, 200)
	reopened, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Secrets() != (config.Secrets{AppID: "app"}) || reopened.Snapshot().Listening || reopened.Snapshot().Processing.ThreadID != "t" {
		t.Fatal("清理后应停用监听并保留目标草稿")
	}
}
