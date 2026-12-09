package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// writeRuntimeFixture 写入与真实 T3 v1 runtime 格式一致的最小模拟数据。
func writeRuntimeFixture(t *testing.T, home, relative, origin string, pid, port int) string {
	t.Helper()
	path := filepath.Join(home, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"version": 1, "pid": pid, "port": port, "origin": origin, "startedAt": time.Now().UTC().Format(time.RFC3339Nano),
		"serverVersion": "0.1.0", "ownerId": "ignored", "managedPolicy": nil, "token": "never-read",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, payload, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestDiscovery 验证默认 userdata、开发目录及覆盖优先级，以及非法状态拒绝。
func TestDiscovery(t *testing.T) {
	home := t.TempDir()
	dev := filepath.Join("dev", "server-runtime.json")
	userdata := filepath.Join("userdata", "server-runtime.json")
	writeRuntimeFixture(t, home, dev, "http://127.0.0.1:1234", os.Getpid(), 1234)
	t.Setenv("T3CODE_HOME", home)
	state, err := discover(T3Options{})
	if err != nil || state.Port != 1234 {
		t.Fatalf("dev: %+v, %v", state, err)
	}
	path := writeRuntimeFixture(t, home, userdata, "http://localhost:5678", os.Getpid(), 5678)
	state, err = discover(T3Options{})
	if err != nil || state.Origin != "http://127.0.0.1:5678" || state.PID != os.Getpid() {
		t.Fatalf("userdata: %+v, %v", state, err)
	}
	state, err = discover(T3Options{Port: 9999})
	if err != nil || state.Port != 9999 || state.PID != 0 {
		t.Fatalf("override: %+v, %v", state, err)
	}
	writeRuntimeFixture(t, home, userdata, "http://127.0.0.1:5678", 0, 5678)
	if _, err := discover(T3Options{}); err == nil {
		t.Fatal("接受了无效 PID")
	}
	writeRuntimeFixture(t, home, userdata, "http://127.0.0.1:5678", os.Getpid(), 1234)
	if _, err := discover(T3Options{}); err == nil {
		t.Fatal("接受端口不符的 runtime")
	}
	writeRuntimeFixture(t, home, userdata, "http://192.0.2.1:5678", os.Getpid(), 5678)
	if _, err := discover(T3Options{}); err == nil {
		t.Fatal("接受非 loopback runtime")
	}
	if err := os.WriteFile(path, []byte(`{"version":2,"secret":"never-read"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := discover(T3Options{}); err == nil || strings.Contains(err.Error(), "never-read") {
		t.Fatalf("非法 runtime: %v", err)
	}
}

// TestLoopbackOrigin 检查外部地址、凭据、非根路径和非法端口均不会用于连接。
func TestLoopbackOrigin(t *testing.T) {
	for _, raw := range []string{"http://example.com:80", "http://0.0.0.0:80", "http://127.0.0.1.evil:80", "http://user:secret@127.0.0.1:80", "http://127.0.0.1:80/mcp", "http://127.0.0.1:80?token=secret", "http://127.0.0.1:80#secret", "http://127.0.0.1:0", "http://127.0.0.1:65536", "http://127.0.0.1", "https://127.0.0.1:443", "http://[::1%25zone]:80"} {
		if _, _, err := loopbackOrigin(raw); err == nil {
			t.Errorf("接受了不安全 origin: %s", raw)
		}
	}
	for _, raw := range []string{"http://127.0.0.1:80", "http://localhost:80/", "http://[::1]:80"} {
		if _, port, err := loopbackOrigin(raw); err != nil || port != 80 {
			t.Errorf("拒绝了本地 origin: %s", raw)
		}
	}
}

// initializeResult 返回真实协议标识示例。
func initializeResult() string {
	return `{"protocolVersion":"2025-06-18","serverInfo":{"name":"T3 Code","version":"0.1.0"},"capabilities":{"tools":{}}}`
}

// TestHealthSession 验证 JSON/SSE、会话头传递、取消与执行权限的明确分离。
func TestHealthSession(t *testing.T) {
	for _, sse := range []bool{false, true} {
		t.Run(fmt.Sprint("sse=", sse), func(t *testing.T) {
			var mu sync.Mutex
			var methods []string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer mock-secret" || r.Header.Get("MCP-Protocol-Version") != protocolVersion {
					t.Error("错误协议头")
				}
				if r.Header.Get("Accept") != "application/json, text/event-stream" {
					t.Error("错误 Accept")
				}
				if r.Method == http.MethodDelete {
					mu.Lock()
					methods = append(methods, "DELETE")
					mu.Unlock()
					if r.Header.Get("Mcp-Session-Id") != "mock-session" {
						t.Error("缺少会话头")
					}
					w.WriteHeader(http.StatusNoContent)
					return
				}
				var call struct {
					Method string
					ID     int
					Params map[string]any
				}
				if json.NewDecoder(r.Body).Decode(&call) != nil {
					t.Error("请求格式错误")
					w.WriteHeader(400)
					return
				}
				mu.Lock()
				methods = append(methods, call.Method)
				mu.Unlock()
				if call.Method != "initialize" && r.Header.Get("Mcp-Session-Id") != "mock-session" {
					t.Error("未复用会话头")
				}
				var data string
				switch call.Method {
				case "initialize":
					if call.Params["protocolVersion"] != protocolVersion || r.Header.Get("Mcp-Session-Id") != "" {
						t.Error("初始化格式错误")
					}
					w.Header().Set("Mcp-Session-Id", "mock-session")
					data = initializeResult()
				case "notifications/initialized":
					w.WriteHeader(202)
					return
				case "tools/list":
					data = `{"tools":[{"name":"t3_thread_launch"},{"name":"t3_thread_send"}]}`
				default:
					t.Errorf("禁止的调用 %s", call.Method)
					w.WriteHeader(400)
					return
				}
				if sse {
					w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
					fmt.Fprintf(w, ": heartbeat\r\n\r\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\"}\r\n\r\nevent: message\ndata: {\"jsonrpc\":\"2.0\",\ndata: \"id\":%d,\"result\":%s}\n\n", call.ID, data)
				} else {
					w.Header().Set("Content-Type", "application/json")
					fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, call.ID, data)
				}
			}))
			defer server.Close()
			runner := NewT3CodeRunner(T3Options{Origin: server.URL, BearerToken: "mock-secret"})
			health := runner.HealthCheck(context.Background())
			if !health.Available || health.ReadOnlyAvailable || health.ExecutionBlocked == "" || health.ProtocolVersion != protocolVersion || health.LinkedEnvironments != nil {
				t.Fatalf("health: %+v", health)
			}
			if _, err := runner.RunTurn(context.Background(), TurnRequest{ThreadID: "existing", Prompt: "read", SystemPrompt: "read only"}); !errors.Is(err, ErrReadOnlyUnavailable) {
				t.Fatalf("RunTurn: %v", err)
			}
			mu.Lock()
			defer mu.Unlock()
			want := "initialize,notifications/initialized,tools/list,DELETE"
			if got := strings.Join(methods, ","); got != want {
				t.Fatalf("got %s, want %s", got, want)
			}
		})
	}
}

// TestHealthRejectsUntrustedResponses 验证未认证、协议伪装及重定向均不报告可用，也不泄露凭据。
func TestHealthRejectsUntrustedResponses(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"unauthorized": func(w http.ResponseWriter, r *http.Request) { http.Error(w, "mock-secret", 401) },
		"redirect":     func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://192.0.2.1:8080/mcp", 302) },
		"wrong server": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":`+strings.Replace(initializeResult(), "T3 Code", "other", 1)+`}`)
		},
		"wrong ID": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":42,"result":`+initializeResult()+`}`)
		},
		"rpc error": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"error":{"code":-1,"message":"mock-secret"}}`)
		},
		"bad protocol": func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"jsonrpc":"2.0","id":1,"result":`+strings.Replace(initializeResult(), protocolVersion, "2024-11-05", 1)+`}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := httptest.NewServer(handler)
			defer s.Close()
			h := NewT3CodeRunner(T3Options{Origin: s.URL, BearerToken: "mock-secret"}).HealthCheck(context.Background())
			if h.Available || h.ReadOnlyAvailable || h.Error == "" || strings.Contains(h.Error, "mock-secret") {
				t.Fatalf("health: %+v", h)
			}
		})
	}
}

// TestCancellation 验证取消正在等待的状态查询会终止 HTTP 等待、通知同一会话并清理会话。
func TestCancellation(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan int, 1)
	deleted := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleted <- struct{}{}
			w.WriteHeader(204)
			return
		}
		var req struct {
			Method string
			ID     int
			Params struct{ RequestID int }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		switch req.Method {
		case "initialize":
			w.Header().Set("Mcp-Session-Id", "mock-session")
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, req.ID, initializeResult())
		case "notifications/initialized":
			w.WriteHeader(202)
		case "tools/list":
			close(started)
			<-r.Context().Done()
		case "notifications/cancelled":
			if r.Header.Get("Mcp-Session-Id") != "mock-session" {
				t.Error("取消未关联原会话")
			}
			cancelled <- req.Params.RequestID
			w.WriteHeader(202)
		default:
			t.Errorf("禁止的调用 %s", req.Method)
			w.WriteHeader(400)
		}
	}))
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan RunnerHealth, 1)
	go func() { result <- NewT3CodeRunner(T3Options{Origin: server.URL}).HealthCheck(ctx) }()
	select {
	case <-started:
		cancel()
	case <-time.After(3 * time.Second):
		t.Fatal("未收到 tools/list")
	}
	select {
	case health := <-result:
		if health.Available || !strings.Contains(health.Error, "canceled") {
			t.Fatalf("health: %+v", health)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("取消未结束探测")
	}
	select {
	case id := <-cancelled:
		if id != 2 {
			t.Fatalf("取消 ID: %d", id)
		}
	default:
		t.Fatal("未发送取消通知")
	}
	select {
	case <-deleted:
	default:
		t.Fatal("未清理会话")
	}
}
