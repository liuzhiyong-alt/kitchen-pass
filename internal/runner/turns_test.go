package runner

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// toolServer 在真实 HTTP 边界记录工具参数。未预期的工具调用必须失败。
func toolServer(t *testing.T, respond func(string, map[string]any) string) *T3CodeRunner {
	t.Helper()
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ID     int
			Method string
			Params struct {
				Name      string
				Arguments map[string]any
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch request.Method {
		case "initialize":
			result = initializeResult()
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/call":
			data := respond(request.Params.Name, request.Params.Arguments)
			result = `{"structuredContent":` + data + `}`
		default:
			t.Errorf("意外调用 %s", request.Method)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, request.ID, result)
	}))
	t.Cleanup(s.Close)
	return NewT3CodeRunner(T3Options{Origin: s.URL, BearerToken: "test-token"})
}

// TestTurnTargets 确认工作区、权限和模型只在创建时指定，续聊不改变 T3 目标。
func TestTurnTargets(t *testing.T) {
	for _, kind := range []string{"root", "existing_worktree", "worktree", "continue", "fresh"} {
		t.Run(kind, func(t *testing.T) {
			req := TurnRequest{ProjectID: "p", RequestID: "message-key", Prompt: "question", Workspace: kind, Worktree: "base", Model: "m", Provider: "codex", FreshContext: kind == "fresh"}
			if kind == "continue" || kind == "fresh" {
				req.ThreadID = "t"
			}
			r := toolServer(t, func(name string, a map[string]any) string {
				switch name {
				case "t3_project_read":
					return `{"id":"p"}`
				case "t3_thread_launch", "t3_thread_send":
					if a["clientRequestId"] != req.RequestID || a["message"] != req.Prompt {
						t.Error("请求键或消息不匹配")
					}
					if req.ThreadID != "" {
						if name != "t3_thread_send" || a["threadId"] != "t" || a["mode"] != "queue" || a["freshContext"] != req.FreshContext || a["modelSelection"] != nil || a["runtimeMode"] != nil {
							t.Errorf("续聊参数不符 %v", a)
						}
					} else {
						strategy, _ := a["workspaceStrategy"].(map[string]any)
						model, _ := a["modelSelection"].(map[string]any)
						if name != "t3_thread_launch" || a["runtimeMode"] != "approval-required" || strategy["type"] != kind || model["instanceId"] != "codex" || model["model"] != "m" {
							t.Errorf("新建参数不符 %v", a)
						}
						if kind == "worktree" && strategy["baseRef"] != "base" || kind == "existing_worktree" && strategy["worktreePath"] != "base" {
							t.Error("工作区参数缺失")
						}
					}
					return `{"threadId":"t","runId":"r"}`
				case "t3_thread_wait":
					if a["runId"] != "r" || a["threadId"] != "t" {
						t.Error("未指定轮次")
					}
					return `{"threadId":"t","runId":"r","status":"completed"}`
				case "t3_thread_read":
					if a["limit"] == float64(1) {
						return `{"thread":{"threadId":"t","projectId":"p","runtimeMode":"approval-required"}}`
					}
					if a["itemId"] == "i" && a["textOffset"] == float64(3) {
						return `{"items":[{"itemId":"i","sourceThreadId":"t","runId":"r","text":"two"}]}`
					}
					if a["beforePosition"] == float64(9) {
						return `{"items":[{"type":"assistant_message","sourceThreadId":"t","runId":"r","itemId":"i","text":"one","textTruncated":true,"nextTextOffset":3}]}`
					}
					return `{"items":[{"type":"assistant_message","sourceThreadId":"t","runId":"another","text":"wrong"}],"earlierPosition":9}`
				default:
					t.Errorf("意外工具 %s", name)
					return "{}"
				}
			})
			out, err := r.RunTurn(t.Context(), req)
			if err != nil || out.Content != "onetwo" || out.ThreadID != "t" || out.RunID != "r" {
				t.Fatalf("轮次结果 %v %v", out, err)
			}
		})
	}
}

// TestStaleThread 避免失效、换项目、权限变化和需要人工介入的会话收到消息。
func TestStaleThread(t *testing.T) {
	for _, change := range []string{`"archived":true`, `"projectId":"other"`, `"runtimeMode":"full-access"`, `"pendingRequestCount":1`} {
		r := toolServer(t, func(name string, _ map[string]any) string {
			switch name {
			case "t3_project_read":
				return `{"id":"p"}`
			case "t3_thread_read":
				return `{"thread":{"projectId":"p","threadId":"t","runtimeMode":"approval-required",` + change + `}}`
			default:
				t.Error("错误执行", name)
				return "{}"
			}
		})
		_, err := r.RunTurn(t.Context(), TurnRequest{ProjectID: "p", RequestID: "key", ThreadID: "t", Prompt: "question", RuntimeMode: "approval-required"})
		if err == nil || strings.Contains(change, "pending") && !errors.Is(err, ErrApprovalRequired) {
			t.Fatal(change, err)
		}
	}
}

// TestCatalog 验证项目分页及选择目标时展示的真实字段映射。
func TestCatalog(t *testing.T) {
	r := toolServer(t, func(name string, a map[string]any) string {
		switch name {
		case "t3_project_list":
			if a["cursor"] == nil {
				return `{"projects":[{"id":"old","archivedAt":"2026"}],"nextCursor":1}`
			}
			return `{"projects":[{"id":"p","title":"project","workspaceRoot":"/root","defaultModelSelection":{"instanceId":"codex","model":"m"}}]}`
		case "orchestrator_capabilities":
			return `{"providers":[{"providerInstanceId":"codex","models":[{"id":"m","label":"model"}]}]}`
		case "t3_thread_list":
			return `{"threads":[{"threadId":"t","projectId":"p","runtimeMode":"approval-required"},{"threadId":"child","projectId":"p","readOnly":true}]}`
		case "t3_worktree_list":
			return `{"refs":[{"name":"main","worktreePath":"/root"},{"name":"dev","worktreePath":"/dev"}]}`
		default:
			t.Error("未知调用", name)
			return "{}"
		}
	})
	cat, err := r.Catalog(t.Context(), "p")
	if err != nil || len(cat.Projects) != 1 || cat.Projects[0].Model != "m" || len(cat.Models) != 1 || cat.Models[0].Provider != "codex" || len(cat.Threads) != 1 || cat.Threads[0].ID != "t" || len(cat.Worktrees) != 1 || cat.Worktrees[0].ID != "/dev" {
		t.Fatal(cat, err)
	}
}
