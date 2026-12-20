package gui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
)

// importTransport 拦截 SDK 全部请求，只接受认证和群名单查询。
type importTransport struct{ lastName string }

// RoundTrip 模拟两页用户及独立机器人列表，末页可在确认期间改变。
func (tr *importTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	var body string
	switch r.URL.Path {
	case "/open-apis/auth/v3/tenant_access_token/internal":
		body = `{"code":0,"tenant_access_token":"test","expire":7200}`
	case "/open-apis/im/v1/chats/g/members":
		if r.URL.Query().Get("page_token") == "" {
			var users []string
			for i := range 51 {
				users = append(users, fmt.Sprintf(`{"member_id":"u%d","name":"同事%d"}`, i, i%50))
			}
			body = `{"code":0,"data":{"items":[` + strings.Join(users, ",") + `],"has_more":true,"page_token":"next"}}`
		} else {
			body = fmt.Sprintf(`{"code":0,"data":{"items":[{"member_id":"me","name":%q}]}}`, tr.lastName)
		}
	case "/open-apis/im/v1/chats/g/members/bots":
		body = `{"code":0,"data":{"items":[{"bot_id":"bot","bot_name":"本人"}]}}`
	default:
		return nil, errors.New("未授权的请求")
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// importFixture 在临时目录使用真实配置事务和飞书 SDK，不访问网络。
func importFixture(t *testing.T) (Agent, *importTransport) {
	t.Helper()
	a := agentFixture(t)
	tr := &importTransport{lastName: "本人"}
	old := http.DefaultTransport
	http.DefaultTransport = tr
	t.Cleanup(func() { http.DefaultTransport = old })
	if err := a.Config.SaveSecrets(config.Secrets{AppID: t.Name(), AppSecret: "test"}); err != nil {
		t.Fatal(err)
	}
	a.ClientForApp = func(app string) (*feishu.Client, error) {
		return feishu.New(feishu.Config{AppID: app, AppSecret: "test"})
	}
	return a, tr
}

// TestAgentImportGroup 验证分页、超过 50 人、已有映射、一次确认及再次预览。
func TestAgentImportGroup(t *testing.T) {
	a, _ := importFixture(t)
	old := config.Colleague{ID: "existing", Name: "旧名", UserOpenID: "u0", BotOpenID: "bot", BotName: "旧机器人", Aliases: []string{"别名"}}
	if err := a.Config.Update(func(c *config.Config) error { c.Feishu.Colleagues = []config.Colleague{old}; return nil }); err != nil {
		t.Fatal(err)
	}
	before := a.Config.Snapshot()
	calls := 0
	a.Confirm = func(_ context.Context, notice string) bool {
		calls++
		if !strings.Contains(notice, "新增 51 人") || !strings.Contains(notice, "未列出") || len([]rune(notice)) > 1200 {
			t.Fatal(notice)
		}
		return true
	}
	p := mcpserver.AgentPatch{ImportMembers: &mcpserver.MemberImport{ChatID: "g"}}
	preview, err := a.AgentConfigure(t.Context(), p, false)
	if err != nil || calls != 0 || !reflect.DeepEqual(before, a.Config.Snapshot()) {
		t.Fatal(err)
	}
	result := preview.(map[string]any)
	plan := result["import_members"].(*memberImportPlan)
	if plan.Users != 52 || plan.Selected != 52 || len(plan.Added) != 51 || len(plan.Skipped) != 1 || plan.Skipped[0].ID != "u0" || len(plan.Bots) != 1 || plan.Bots[0].ID != "bot" {
		t.Fatal(plan)
	}
	applied, err := a.AgentConfigure(t.Context(), result["patch"].(mcpserver.AgentPatch), true)
	if err != nil || calls != 1 || applied.(map[string]any)["applied"] != true {
		t.Fatal(err)
	}
	got := a.Config.Snapshot()
	if len(got.Feishu.Colleagues) != 52 || !reflect.DeepEqual(got.Feishu.Colleagues[0], old) {
		t.Fatal(got.Feishu)
	}
	for _, m := range got.Feishu.Colleagues[1:] {
		if m.UserOpenID == "" || m.ID == "" || m.BotOpenID != "" || m.BotName != "" {
			t.Fatal(m)
		}
	}
	again, err := a.AgentConfigure(t.Context(), p, false)
	if err != nil || again.(map[string]any)["changed"] != false || calls != 1 {
		t.Fatal(again, err)
	}
}

// TestAgentImportSelection 重名只查询，指定身份才导入，名单变化时整批失效。
func TestAgentImportSelection(t *testing.T) {
	a, tr := importFixture(t)
	ctx := t.Context()
	matches, err := a.AgentMembers(ctx, "g", "同事0")
	if err != nil || matches.(map[string]any)["count"] != 2 {
		t.Fatal(matches, err)
	}
	p := mcpserver.AgentPatch{ImportMembers: &mcpserver.MemberImport{ChatID: "g", UserOpenIDs: []string{"me", "u50"}}}
	for _, bad := range []*mcpserver.MemberImport{{ChatID: "blocked"}, {ChatID: "g", UserOpenIDs: []string{"bot"}}, {ChatID: "g", UserOpenIDs: []string{"u0", "missing"}}, {ChatID: "g", UserOpenIDs: []string{"me", "me"}}} {
		if _, err := a.AgentConfigure(ctx, mcpserver.AgentPatch{ImportMembers: bad}, false); err == nil {
			t.Fatal(bad)
		}
	}
	preview, err := a.AgentConfigure(ctx, p, false)
	if err != nil {
		t.Fatal(err)
	}
	patch := preview.(map[string]any)["patch"].(mcpserver.AgentPatch)
	if _, err = a.AgentConfigure(ctx, p, true); !errors.Is(err, mcpserver.ErrImportChanged) {
		t.Fatal(err)
	}
	tr.lastName = "改名"
	if _, err = a.AgentConfigure(ctx, patch, true); !errors.Is(err, mcpserver.ErrImportChanged) {
		t.Fatal(err)
	}
	tr.lastName = "本人"
	if _, err = a.AgentConfigure(ctx, patch, true); !errors.Is(err, mcpserver.ErrAgentDenied) {
		t.Fatal(err)
	}
	a.Confirm = func(context.Context, string) bool { tr.lastName = "改名"; return true }
	if _, err = a.AgentConfigure(ctx, patch, true); !errors.Is(err, mcpserver.ErrImportChanged) || len(a.Config.Snapshot().Feishu.Colleagues) != 0 {
		t.Fatal(err)
	}
	tr.lastName = "本人"
	a.Confirm = func(context.Context, string) bool { return true }
	if _, err = a.AgentConfigure(ctx, patch, true); err != nil {
		t.Fatal(err)
	}
	got := a.Config.Snapshot().Feishu.Colleagues
	if len(got) != 2 || got[0].UserOpenID != "me" || got[1].UserOpenID != "u50" || got[0].BotOpenID != "" {
		t.Fatal(got)
	}
}

// TestAgentImportCombined 验证组合补丁不能隐藏其他更改，也不能套用旧团队的预览。
func TestAgentImportCombined(t *testing.T) {
	a, _ := importFixture(t)
	prompt := strings.Repeat("长", 1200)
	p := mcpserver.AgentPatch{ImportMembers: &mcpserver.MemberImport{ChatID: "g"}, Prompt: &prompt}
	if _, err := a.AgentConfigure(t.Context(), p, false); !errors.Is(err, mcpserver.ErrImportNoticeTooLong) {
		t.Fatal(err)
	}
	prompt = "短"
	preview, err := a.AgentConfigure(t.Context(), p, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Config.Update(func(c *config.Config) error {
		c.Feishu.Colleagues = []config.Colleague{{ID: "local", Name: "已有", UserOpenID: "me"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = a.AgentConfigure(t.Context(), preview.(map[string]any)["patch"].(mcpserver.AgentPatch), true); !errors.Is(err, mcpserver.ErrImportChanged) {
		t.Fatal(err)
	}
}
