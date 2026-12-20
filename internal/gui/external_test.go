package gui

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
)

// postExternal 通过本机管理路由验证请求，测试中不启动系统浏览器。
func postExternal(t *testing.T, a *API, path, body string, want int) string {
	t.Helper()
	r := httptest.NewRequest("POST", "http://127.0.0.1:18900/api/"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:52400"
	w := httptest.NewRecorder()
	a.Handler().ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	return w.Body.String()
}

// TestExternalPages 覆盖固定入口、不可信清单、失败重试和普通浏览器回退。
func TestExternalPages(t *testing.T) {
	const page = "https://github.com/liuzhiyong-alt/kitchen-pass/releases/tag/v1.2.3"
	const feishu = `{"target":"feishu"}`
	const release = `{"target":"release"}`
	var opened []string
	var candidate string
	a := API{Events: NewEvents(), Ops: Operations{
		UpdateStatus: func() any { return update.Status{URL: candidate} },
		OpenBrowser:  func(target string) error { opened = append(opened, target); return nil },
	}}
	// 即使调用者提交完整链接或清单冒用仓库前缀，也不能交给桌面打开。
	for _, body := range []string{`{"target":"t3"}`, `{"target":"https://example.com"}`, `{"target":"feishu","url":"file:///tmp"}`} {
		postExternal(t, &a, "app/open", body, 400)
	}
	for _, candidate = range []string{"https://example.org", page + "/../download", page + "?redirect=x", strings.Replace(page, "github.com", "github.com@evil.example", 1), "javascript:alert(1)"} {
		postExternal(t, &a, "app/open", release, 409)
	}
	candidate = page
	postExternal(t, &a, "app/open", release, 200)
	postExternal(t, &a, "app/open", feishu, 200)
	if len(opened) != 2 || opened[0] != page || opened[1] != "https://open.feishu.cn/app" {
		t.Fatal(opened)
	}
	a.Ops.OpenBrowser = func(string) error { return errors.New("private") }
	if got := postExternal(t, &a, "app/open", feishu, 502); strings.Contains(got, "private") || !strings.Contains(got, "重试") {
		t.Fatal(got)
	}
	a.Ops.OpenBrowser = nil
	if got := postExternal(t, &a, "app/open", feishu, 200); !strings.Contains(got, `"url":"https://open.feishu.cn/app"`) {
		t.Fatal(got)
	}
}

// TestExternalLogin 仅将本次本机注册生成的授权地址传给浏览器。
func TestExternalLogin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/oauth/mcp/register" {
			http.NotFound(w, r)
			return
		}
		JSON(w, 200, map[string]string{"client_id": "local&client"})
	}))
	defer server.Close()
	var opened string
	a := API{Events: NewEvents(), Ops: Operations{
		T3:          func() *runner.T3CodeRunner { return runner.NewT3CodeRunner(runner.T3Options{Origin: server.URL}) },
		OpenBrowser: func(target string) error { opened = target; return nil },
	}}
	postExternal(t, &a, "t3/login", "{}", 200)
	u, err := url.Parse(opened)
	if err != nil || !strings.HasPrefix(opened, server.URL+"/oauth/mcp/authorize?") || u.Query().Get("state") != a.login.state || u.Query().Get("client_id") != "local&client" || u.Query().Get("redirect_uri") != "http://127.0.0.1:18900/t3/callback" {
		t.Fatal("授权目标或参数错误")
	}
}
