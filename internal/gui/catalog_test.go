package gui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
)

// TestCatalogValidation 在本机模拟模型服务短暂中断，验证保存时仅核对所选目标需要的目录。
func TestCatalogValidation(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     int
			Method string
			Params struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch req.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-06-18","serverInfo":{"name":"T3 Code","version":"0.1.0"},"capabilities":{"tools":{}}}`
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/call":
			var data string
			switch req.Params.Name {
			case "t3_project_list":
				data = `{"projects":[{"id":"p","workspaceRoot":"/root"}]}`
			case "t3_thread_list":
				data = `{"threads":[{"projectId":"p","threadId":"t","runtimeMode":"auto"},{"projectId":"other","threadId":"x","runtimeMode":"auto"}]}`
			case "t3_worktree_list":
				data = `{"refs":[]}`
			case "orchestrator_capabilities":
				// 第一次校验耗尽重试，下一次刷新在重试后成功。
				if calls.Add(1) <= 3 {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				data = `{"providers":[{"providerInstanceId":"a","models":[{"id":"m"}]}]}`
			default:
				t.Error(req.Params.Name)
				return
			}
			result = `{"structuredContent":` + data + `}`
		default:
			t.Error(req.Method)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, result)
	}))
	defer server.Close()
	client := runner.NewT3CodeRunner(runner.T3Options{Origin: server.URL, BearerToken: "test"})
	// 直接调用保存与测试共用的真实校验入口。
	check := func(p config.Processing, valid bool) {
		t.Helper()
		if err := validateTarget(t.Context(), client, p); (err == nil) != valid {
			t.Fatalf("%+v: %v", p, err)
		}
	}
	p := config.Processing{Strategy: "new", Workspace: "root"}
	check(p, false)
	p.ProjectID = "p"
	check(p, true)
	fixed := config.Processing{Strategy: "continue", ProjectID: "p", ThreadID: "t", RuntimeMode: "auto"}
	check(fixed, true)
	t.Run("启用自动处理后重读配置", func(t *testing.T) {
		verifyProcessingSave(t, client, fixed)
	})
	fixed.ThreadID = "x"
	check(fixed, false)
	fixed.ThreadID = "t"
	fixed.RuntimeMode = "full-access"
	check(fixed, false)
	if calls.Load() != 0 {
		t.Fatal("默认模型和固定会话不应查询模型")
	}
	p.Provider, p.Model = "a", "m"
	check(p, false)
	check(p, true)
	p.Provider = "b"
	check(p, false)
}

// verifyProcessingSave 用临时配置目录和测试目录服务验证确认前后写盘行为。
func verifyProcessingSave(t *testing.T, client *runner.T3CodeRunner, target config.Processing) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	api := API{Config: cfg, Events: NewEvents(), Ops: Operations{T3: func() *runner.T3CodeRunner { return client }}}
	handler := api.Handler()
	target.Enabled = true
	// 同一目标先不确认再确认，两次均从磁盘回读，避免仅验证进程内状态。
	for _, confirmed := range []bool{false, true} {
		body, err := json.Marshal(map[string]any{"processing": target, "confirmed": confirmed})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("PUT", "http://127.0.0.1:18900/api/processing", bytes.NewReader(body))
		req.RemoteAddr = "127.0.0.1:52400"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		want := http.StatusConflict
		if confirmed {
			want = http.StatusOK
		}
		if w.Code != want {
			t.Fatalf("确认=%t，收到 %d %s", confirmed, w.Code, w.Body.String())
		}
		reopened, err := config.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		got := reopened.Snapshot().Processing
		expected := target
		expected.AutoReplyConfirmed = confirmed
		if got.Enabled != confirmed || got.AutoReplyConfirmed != confirmed || (confirmed && got != expected) {
			t.Fatalf("确认=%t，回读配置为 %+v", confirmed, got)
		}
	}
}
