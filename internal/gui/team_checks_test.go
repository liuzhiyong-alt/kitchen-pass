package gui

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
)

// TestPairTeam 验证同步后通过明确 ID 合并、重名不猜测、冲突时不覆盖。
func TestPairTeam(t *testing.T) {
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error {
		c.Feishu.Colleagues = []config.Colleague{{ID: "a", Name: "同名", UserOpenID: "ou_a"}, {ID: "b", Name: "同名", BotOpenID: "ou_b"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	api := API{Config: cfg, Events: NewEvents()}
	request := func(path, body string, want int) {
		t.Helper()
		r := httptest.NewRequest("POST", "http://127.0.0.1/api/feishu/team"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:30000"
		w := httptest.NewRecorder()
		api.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("响应 %d %s", w.Code, w.Body.String())
		}
	}
	prev := teamRevision(cfg.Snapshot().Feishu)
	request("", `{"id":"a","name":"同名","user_open_id":"ou_a","bot_open_id":"ou_b"}`, 400)
	request("", fmt.Sprintf(`{"id":"a","name":"同名","user_open_id":"ou_a","bot_open_id":"ou_b","team_revision":"%s","pair_id":"b"}`, prev), 200)
	request("/import", fmt.Sprintf(`{"allowed_groups":[],"colleagues":[],"team_revision":"%s"}`, prev), 400)
	got := cfg.Snapshot().Feishu.Colleagues
	if len(got) != 1 || got[0].UserOpenID != "ou_a" || got[0].BotOpenID != "ou_b" {
		t.Fatal(got)
	}
}

// TestFeishuDiagnostics 界面只取得错误类别，SDK 原始信息不能回显。
func TestFeishuDiagnostics(t *testing.T) {
	for reason, err := range map[string]error{
		"member_permission": &feishu.APIError{Operation: "list chat bots", StatusCode: 400, Code: 99991672},
		"permission":        &feishu.APIError{StatusCode: 403},
		"auth":              &feishu.APIError{StatusCode: 401},
		"network":           feishu.ErrNetwork,
		"service":           fmt.Errorf("sensitive-value"),
	} {
		w := httptest.NewRecorder()
		a := API{}
		a.feishuOperation(w, httptest.NewRequest("POST", "/", nil), func(context.Context) error { return err })
		if !strings.Contains(w.Body.String(), reason) || strings.Contains(w.Body.String(), "sensitive-value") {
			t.Fatal(w.Body.String())
		}
	}
}
