package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// fakeBackend 只返回合成数据，不连接飞书；默认不具备发送授权能力。
type fakeBackend struct {
	asks    atomic.Int32
	replies atomic.Int32
	reads   atomic.Int32
	lists   atomic.Int32
}

func (b *fakeBackend) ListColleagues(context.Context, ListColleaguesRequest) (ListColleaguesResult, error) {
	b.lists.Add(1)
	return ListColleaguesResult{Colleagues: []config.Colleague{{ID: "alice", Name: "同事", BotOpenID: "ou_fake"}}, AllowedGroups: []config.GroupEntry{{ID: "group", Enabled: true}}}, nil
}

func (b *fakeBackend) AskColleague(_ context.Context, request AskColleagueRequest) (AskColleagueResult, error) {
	b.asks.Add(1)
	return AskColleagueResult{FeishuThreadID: "thread", URL: "https://example.invalid/thread"}, nil
}

func (b *fakeBackend) ReadThread(_ context.Context, request ReadThreadRequest) (ReadThreadResult, error) {
	b.reads.Add(1)
	if request.ThreadID == "backend-error" {
		return ReadThreadResult{}, errors.New("private-backend-secret")
	}
	return ReadThreadResult{ThreadID: request.ThreadID, Messages: []ThreadMessage{
		{TopicMessage: store.TopicMessage{Role: store.RolePeerHuman, SenderName: "同事", Content: "private-message-body"}},
		{TopicMessage: store.TopicMessage{Role: store.RolePeerAI, SenderName: "机器人", Content: "answer"}},
	}}, nil
}

func (b *fakeBackend) ReplyThread(_ context.Context, request ReplyThreadRequest) (ReplyThreadResult, error) {
	b.replies.Add(1)
	return ReplyThreadResult{FeishuThreadID: request.ThreadID, MessageID: "message"}, nil
}

// approvalBackend 模拟本地用户明确批准、拒绝或取消，绝不执行外部操作。
type approvalBackend struct {
	*fakeBackend
	approve func(context.Context, SendRequest) error
}

func (b *approvalBackend) AuthorizeSend(ctx context.Context, request SendRequest) error {
	return b.approve(ctx, request)
}

// rpcClient 持有真实 HTTP 服务及会话 ID，每次调用均通过 HTTP 客户端。
type rpcClient struct {
	t       *testing.T
	server  *httptest.Server
	session string
}

type rpcResponse struct {
	status  int
	header  http.Header
	body    []byte
	message map[string]any
}

// post 发送 JSON-RPC 请求并完整读取响应，防止连接泄漏。
func (c *rpcClient) post(body string) rpcResponse {
	return c.request(http.MethodPost, body, nil)
}

// request 支持设置错误协议头，以验证服务端拒绝条件。
func (c *rpcClient) request(method, body string, mutate func(*http.Request)) rpcResponse {
	c.t.Helper()
	r, err := http.NewRequest(method, c.server.URL+"/mcp", strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if c.session != "" {
		r.Header.Set(sessionHeader, c.session)
		r.Header.Set(versionHeader, ProtocolVersion)
	}
	if mutate != nil {
		mutate(r)
	}
	response, err := c.server.Client().Do(r)
	if err != nil {
		c.t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		c.t.Fatal(err)
	}
	result := rpcResponse{status: response.StatusCode, header: response.Header, body: data}
	if response.Header.Get("Content-Type") == "application/json" {
		if err := json.Unmarshal(data, &result.message); err != nil {
			c.t.Fatal(err)
		}
	}
	return result
}

const initBody = `{"jsonrpc":"2.0","id":"init","method":"initialize","params":{"protocolVersion":"2099-01-01","capabilities":{},"clientInfo":{"name":"private-client-secret","version":"1"}}}`
const initializedBody = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
const pingBody = `{"jsonrpc":"2.0","id":1,"method":"ping"}`
const listBody = `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`

// initialize 验证协商版本及会话头，按需完成 initialized 通知。
func (c *rpcClient) initialize(ready bool) {
	c.t.Helper()
	r := c.post(initBody)
	c.session = r.header.Get(sessionHeader)
	if r.status != 200 || len(c.session) != 64 || r.result(c.t)["protocolVersion"] != ProtocolVersion {
		c.t.Fatalf("initialize: %+v", r)
	}
	if ready {
		c.ready()
	}
}

func (c *rpcClient) ready() {
	c.t.Helper()
	if r := c.post(initializedBody); r.status != 202 || len(r.body) != 0 {
		c.t.Fatalf("notification: %+v", r)
	}
}

// call 封装 tools/call，参数保持原始 JSON，以便测试非法值。
func (c *rpcClient) call(name, args string) rpcResponse {
	return c.post(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":` + quote(name) + `,"arguments":` + args + `}}`)
}

func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

// result 断言 HTTP 成功及 JSON-RPC 结果对象。
func (r rpcResponse) result(t *testing.T) map[string]any {
	t.Helper()
	result, ok := r.message["result"].(map[string]any)
	if r.status != 200 || !ok {
		t.Fatalf("expected result, got %d %s", r.status, r.body)
	}
	return result
}

// code 断言 JSON-RPC 错误码。
func (r rpcResponse) code(t *testing.T, want int) {
	t.Helper()
	v, ok := r.message["error"].(map[string]any)
	if !ok || v["code"] != float64(want) {
		t.Fatalf("expected code %d, got %d %s", want, r.status, r.body)
	}
}

// newFixture 创建临时 SQLite 与真实 HTTP 监听服务。
func newFixture(t *testing.T, backend Backend) (*Server, *store.Store, *rpcClient, *atomic.Int32) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	calls := new(atomic.Int32)
	s := New(backend, db, func() { calls.Add(1) })
	h := httptest.NewServer(s)
	t.Cleanup(h.Close)
	h.Client().Timeout = 5 * time.Second
	return s, db, &rpcClient{t: t, server: h}, calls
}

// TestLifecycle 验证初始化、工具发现、ID、通知、会话隔离和删除行为。
func TestLifecycle(t *testing.T) {
	s, _, c, _ := newFixture(t, &fakeBackend{})
	if r := c.post(pingBody); r.status != 400 {
		t.Fatalf("missing session: %+v", r)
	}
	c.initialize(false)
	if r := c.post(pingBody); r.result(t) == nil || r.message["id"] != float64(1) {
		t.Fatalf("ping: %+v", r)
	}
	c.post(listBody).code(t, -32002)
	c.ready()
	list := c.post(listBody).result(t)["tools"].([]any)
	if len(list) != 11 {
		t.Fatalf("tools: %+v", list)
	}
	for _, item := range list {
		tool := item.(map[string]any)
		schema := tool["inputSchema"].(map[string]any)
		if schema["type"] != "object" || schema["additionalProperties"] != false {
			t.Fatalf("schema: %+v", schema)
		}
	}
	c.post(`{"jsonrpc":"2.0","id":"str","method":"unknown"}`).code(t, -32601)
	if response := c.post(`{"jsonrpc":"2.0","method":"unknown/notification"}`); response.status != 202 || len(response.body) != 0 {
		t.Fatalf("notification: %+v", response)
	}
	if response := c.post(`{"jsonrpc":"2.0","id":9,"result":{}}`); response.status != 202 {
		t.Fatalf("response: %+v", response)
	}
	if r := c.request(http.MethodGet, "", nil); r.status != 405 {
		t.Fatalf("GET: %+v", r)
	}
	other := &rpcClient{t: t, server: c.server}
	other.initialize(true)
	if other.session == c.session {
		t.Fatal("shared session ID")
	}
	if r := c.request(http.MethodPost, pingBody, func(r *http.Request) { r.Header.Set(versionHeader, "unsupported") }); r.status != 400 {
		t.Fatalf("version: %+v", r)
	}
	if status, err := s.Status(context.Background()); err != nil || status.Sessions != 2 || len(status.Tools) != 11 {
		t.Fatalf("status: %+v %v", status, err)
	}
	if r := c.request(http.MethodDelete, "", nil); r.status != 204 {
		t.Fatalf("delete: %+v", r)
	}
	if r := c.post(pingBody); r.status != 404 {
		t.Fatalf("deleted: %+v", r)
	}
	other.post(pingBody).result(t)
}

// TestCallsAndAudit 验证四工具、显式发送批准、记录标签及持久脱敏审计。
func TestCallsAndAudit(t *testing.T) {
	fake := &fakeBackend{}
	var approvals atomic.Int32
	backend := &approvalBackend{fakeBackend: fake, approve: func(_ context.Context, request SendRequest) error {
		approvals.Add(1)
		if request.Ask != nil && request.Ask.Title == "denied" {
			return errors.New("private-approval-secret")
		}
		if request.Reply != nil {
			// 即使授权界面意外修改草稿，实际调用仍须使用原始参数。
			request.Reply.ThreadID = "changed-by-approval"
		}
		return nil
	}}
	s, db, c, events := newFixture(t, backend)
	c.initialize(true)
	list := c.call(toolList, `{}`).result(t)
	if !bytes.Contains([]byte(quoteJSON(list)), []byte("ou_fake")) {
		t.Fatalf("list: %+v", list)
	}
	read := c.call(toolRead, `{"thread_id":"thread"}`).result(t)
	structured := read["structuredContent"].(map[string]any)
	messages := structured["messages"].([]any)
	if messages[0].(map[string]any)["label"] != "[同事-同事]" || messages[1].(map[string]any)["label"] != "[AI-机器人]" {
		t.Fatalf("labels: %+v", messages)
	}
	if r := c.call(toolRead, `{"thread_id":"thread","limit":1}`).result(t)["structuredContent"].(map[string]any)["messages"].([]any); len(r) != 1 {
		t.Fatalf("read limit: %+v", r)
	}
	if r := c.call(toolAsk, `{"colleagues":["alice"],"title":"denied","question":"private-question"}`).result(t); r["isError"] != true {
		t.Fatalf("denied: %+v", r)
	}
	if fake.asks.Load() != 0 {
		t.Fatal("sent despite denial")
	}
	ask := c.call(toolAsk, `{"colleagues":["alice"],"title":"approved","question":"private-question","doc_urls":["https://example.invalid/doc?token=private-url-secret"]}`).result(t)
	if ask["structuredContent"].(map[string]any)["feishu_thread_id"] != "thread" {
		t.Fatalf("ask: %+v", ask)
	}
	if r := c.call(toolReply, `{"thread_id":"thread","content":"private-reply","mention_humans":["alice"]}`).result(t); r["structuredContent"].(map[string]any)["message_id"] != "message" || r["structuredContent"].(map[string]any)["feishu_thread_id"] != "thread" {
		t.Fatalf("reply: %+v", r)
	}
	if r := c.call(toolRead, `{"thread_id":"backend-error"}`); r.result(t)["isError"] != true || strings.Contains(string(r.body), "private-backend-secret") {
		t.Fatalf("backend error: %+v", r)
	}
	if fake.asks.Load() != 1 || fake.replies.Load() != 1 || approvals.Load() != 3 {
		t.Fatalf("calls: %d %d approvals=%d", fake.asks.Load(), fake.replies.Load(), approvals.Load())
	}
	logs, err := db.ListMCPCallLogs(context.Background(), 50)
	if err != nil || len(logs) != 7 || events.Load() != 7 {
		t.Fatalf("logs/events: %+v %v %d", logs, err, events.Load())
	}
	if strings.Contains(quoteJSON(logs), "private-") {
		t.Fatalf("sensitive audit: %+v", logs)
	}
	if status, err := s.Status(context.Background()); err != nil || len(status.RecentCalls) != 7 {
		t.Fatalf("status: %+v %v", status, err)
	}
}

// quoteJSON 仅用于测试结果内容断言。
func quoteJSON(value any) string { b, _ := json.Marshal(value); return string(b) }

// TestInvalidCalls 验证非法参数不触发后端；未注入显式授权时发送失败。
func TestInvalidCalls(t *testing.T) {
	backend := &fakeBackend{}
	_, db, c, _ := newFixture(t, backend)
	c.initialize(true)
	for _, tc := range []struct{ name, args string }{
		{toolList, `{"unexpected":true}`}, {toolList, `null`}, {"private-unknown-tool", `{}`},
		{toolAsk, `{"colleagues":[],"title":"t","question":"q"}`}, {toolAsk, `{"colleagues":["alice"],"title":"t"}`},
		{toolAsk, `{"colleagues":["alice"],"title":"t","question":"q","doc_urls":["file:///local"]}`},
		{toolAsk, `{"colleagues":[null],"title":"t","question":"q"}`},
		{toolRead, `{"thread_id":"t","limit":0}`}, {toolRead, `{"thread_id":"t","limit":201}`}, {toolRead, `{"thread_id":"t","limit":1.5}`},
		{toolRead, `{"thread_id":"t","limit":null}`}, {toolRead, `{"thread_id":"t","Thread_ID":"other"}`}, {toolRead, `{"thread_id":"t","thread_id":"other"}`},
		{toolReply, `{"thread_id":"t","content":"   "}`}, {toolReply, `{"thread_id":"t","content":` + quote(strings.Repeat("字", 12001)) + `}`},
	} {
		c.call(tc.name, tc.args).code(t, -32602)
	}
	if r := c.call(toolReply, `{"thread_id":"t","content":"valid"}`).result(t); r["isError"] != true {
		t.Fatalf("unauthorized: %+v", r)
	}
	if r := c.post(`{"jsonrpc":"2.0","method":"tools/call","params":{"name":"feishu_ask_colleague","arguments":{"colleagues":["alice"],"title":"t","question":"q"}}}`); r.status != 202 {
		t.Fatalf("notification: %+v", r)
	}
	if backend.asks.Load() != 0 || backend.replies.Load() != 0 || backend.lists.Load() != 0 || backend.reads.Load() != 0 {
		t.Fatal("invalid call reached backend")
	}
	logs, err := db.ListMCPCallLogs(context.Background(), 50)
	if err != nil || len(logs) != 16 || strings.Contains(quoteJSON(logs), "private-unknown-tool") {
		t.Fatalf("audit: %+v %v", logs, err)
	}
}

// TestTransportBoundaries 使用真实 HTTP 验证 Origin/Host、媒体类型、协议错误与请求大小。
func TestTransportBoundaries(t *testing.T) {
	_, _, c, _ := newFixture(t, &fakeBackend{})
	for _, tc := range []struct {
		want   int
		mutate func(*http.Request)
	}{
		{403, func(r *http.Request) { r.Header.Set("Origin", "https://evil.invalid") }},
		{403, func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{403, func(r *http.Request) { r.Host = "evil.invalid" }},
		{403, func(r *http.Request) { r.Header.Add("Origin", c.server.URL); r.Header.Add("Origin", c.server.URL) }},
		{406, func(r *http.Request) { r.Header.Set("Accept", "application/json") }},
		{415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }},
	} {
		if r := c.request(http.MethodPost, initBody, tc.mutate); r.status != tc.want {
			t.Fatalf("want %d got %+v", tc.want, r)
		}
	}
	if r := c.request(http.MethodPost, initBody, func(r *http.Request) { r.Header.Set("Origin", c.server.URL) }); r.status != 200 {
		t.Fatalf("same origin rejected: %+v", r)
	}
	c.post(`{"jsonrpc":`).code(t, -32700)
	c.post(`[{"jsonrpc":"2.0","id":1,"method":"ping"}]`).code(t, -32600)
	c.post(`{"jsonrpc":"2.0","id":null,"method":"ping"}`).code(t, -32600)
	if r := c.post(strings.Repeat("x", maxBody+1)); r.status != 413 {
		t.Fatalf("oversize: %+v", r)
	}
	// RemoteAddr 无法由真实 loopback 客户端伪造，通过 handler 请求验证非本地边界。
	r := httptest.NewRequest(http.MethodPost, c.server.URL+"/mcp", strings.NewReader(initBody))
	r.RemoteAddr = "192.0.2.1:8000"
	w := httptest.NewRecorder()
	New(nil, nil, nil).ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("non-loopback: %d", w.Code)
	}
}

// TestCancellation 验证取消通知阻止尚在授权步骤的发送，不影响其他会话。
func TestCancellation(t *testing.T) {
	entered := make(chan struct{})
	fake := &fakeBackend{}
	backend := &approvalBackend{fakeBackend: fake, approve: func(ctx context.Context, _ SendRequest) error {
		close(entered)
		<-ctx.Done()
		return nil // 模拟授权界面结束时误返回 nil，服务仍须检查取消状态。
	}}
	_, db, c, _ := newFixture(t, backend)
	c.initialize(true)
	other := &rpcClient{t: t, server: c.server}
	other.initialize(true)
	done := make(chan rpcResponse, 1)
	go func() { done <- c.call(toolReply, `{"thread_id":"t","content":"draft"}`) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("approval not entered")
	}
	other.post(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`)
	select {
	case <-done:
		t.Fatal("another session cancelled request")
	default:
	}
	if r := c.post(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`); r.status != 202 {
		t.Fatalf("cancel: %+v", r)
	}
	select {
	case r := <-done:
		if r.result(t)["isError"] != true {
			t.Fatal("expected cancel error")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("not cancelled")
	}
	if fake.replies.Load() != 0 {
		t.Fatal("cancelled request sent")
	}
	logs, err := db.ListMCPCallLogs(context.Background(), 50)
	if err != nil || len(logs) != 1 || logs[0].StatusCode != 403 {
		t.Fatalf("audit: %+v %v", logs, err)
	}
}

// TestAuditUnavailable 验证审计依赖关闭时不得执行工具或授权发送。
func TestAuditUnavailable(t *testing.T) {
	fake := &fakeBackend{}
	var approvals atomic.Int32
	backend := &approvalBackend{fakeBackend: fake, approve: func(context.Context, SendRequest) error {
		approvals.Add(1)
		return nil
	}}
	_, db, c, _ := newFixture(t, backend)
	c.initialize(true)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, args string }{
		{toolList, `{}`}, {toolReply, `{"thread_id":"t","content":"draft"}`},
	} {
		if r := c.call(tc.name, tc.args).result(t); r["isError"] != true {
			t.Fatalf("expected audit error: %+v", r)
		}
	}
	if fake.lists.Load() != 0 || fake.replies.Load() != 0 || approvals.Load() != 0 {
		t.Fatal("tool executed without audit")
	}
}

// TestSessionExpiryAndLimit 验证会话容量限制与过期清理，不等待真实 TTL。
func TestSessionExpiryAndLimit(t *testing.T) {
	s := New(nil, nil, nil)
	var oldest string
	for i := 0; i < maxSessions; i++ {
		id, err := s.createSession(ProtocolVersion)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			oldest = id
		}
	}
	if _, err := s.createSession(ProtocolVersion); err == nil {
		t.Fatal("session capacity not enforced")
	}
	s.mu.Lock()
	s.sessions[oldest].lastSeen = time.Now().Add(-sessionTTL)
	s.mu.Unlock()
	if _, _, ok := s.getSession(oldest); ok {
		t.Fatal("expired session was retained")
	}
	if _, err := s.createSession(ProtocolVersion); err != nil {
		t.Fatal(err)
	}
}
