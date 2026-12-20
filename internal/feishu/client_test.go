package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// transportFunc 是只在测试中使用的 HTTP 替身，不访问网络。
type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// response 创建模拟飞书 JSON 响应，SDK 仍执行真实编码、认证、分页流程。
func response(r *http.Request, status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}
}

// mockClient 为每个测试使用独立凭证，避免 SDK token 缓存干扰；所有请求都必须走替身。
func mockClient(t *testing.T, handler transportFunc) *Client {
	t.Helper()
	return newClient(Config{AppID: "cli_" + t.Name(), AppSecret: "fake-secret", Domain: FeishuDomain}, transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "open.feishu.cn" {
			t.Errorf("unexpected host: %s", r.URL.Host)
			return nil, errors.New("unexpected host")
		}
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body["app_secret"] != "fake-secret" || body["app_id"] != "cli_"+t.Name() {
				t.Error("unexpected token request")
			}
			return response(r, 200, `{"code":0,"tenant_access_token":"fake-token","expire":7200}`), nil
		}
		if r.URL.Path != "/callback/ws/endpoint" && r.Header.Get("Authorization") != "Bearer fake-token" {
			t.Error("missing SDK token")
		}
		return handler(r)
	}))
}

// TestTeamQueries 验证 bot 信息、群分页、排除私聊、群用户及机器人读取。
func TestTeamQueries(t *testing.T) {
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		var body string
		if r.Method != "GET" {
			t.Error("unexpected method")
		}
		switch r.URL.Path {
		case "/open-apis/bot/v3/info":
			body = `{"code":0,"bot":{"open_id":"ou_self","app_name":"Bot"}}`
		case "/open-apis/im/v1/chats":
			if r.URL.Query().Get("page_token") == "" {
				body = `{"code":0,"data":{"items":[{"chat_id":"oc_a","name":"Team","chat_mode":"topic"}],"has_more":true,"page_token":"next"}}`
			} else {
				body = `{"code":0,"data":{"items":[{"chat_id":"oc_b","name":"Other"},{"chat_id":"oc_p","chat_mode":"p2p"}],"has_more":false}}`
			}
		case "/open-apis/im/v1/chats/oc_a/members":
			if r.URL.Query().Get("member_id_type") != "open_id" {
				t.Error("wrong member ID type")
			}
			body = `{"code":0,"data":{"items":[{"member_id":"ou_human","name":"Human"}]}}`
		case "/open-apis/im/v1/chats/oc_a/members/bots":
			body = `{"code":0,"data":{"items":[{"bot_id":"ou_otherbot","bot_name":"Other Bot"}]}}`
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return response(r, 404, `{"code":1}`), nil
		}
		return response(r, 200, body), nil
	})
	res, err := c.Test(context.Background())
	if err != nil || res.Bot.OpenID != "ou_self" || len(res.Groups) != 2 || res.Groups[1].ChatID != "oc_b" {
		t.Fatalf("unexpected result: %+v %v", res, err)
	}
	members, err := c.ListMembers(context.Background(), "oc_a")
	if err != nil || len(members) != 2 || members[0].Type != "user" || members[1].Type != "app" || members[1].ID != "ou_otherbot" || members[1].Name != "Other Bot" {
		t.Fatalf("unexpected members: %+v %v", members, err)
	}
}

// TestMessages 验证话题历史、显式发送授权、真实 SDK 请求参数及返回 ID。
func TestMessages(t *testing.T) {
	var writes int
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			q := r.URL.Query()
			if q.Get("container_id_type") != "thread" || q.Get("container_id") != "omt_a" || q.Get("sort_type") != "ByCreateTimeDesc" {
				t.Error("wrong thread query")
			}
			if q.Get("page_token") == "" {
				return response(r, 200, `{"code":0,"data":{"has_more":true,"page_token":"p2","items":[{"message_id":"om_reply","root_id":"om_root","thread_id":"omt_a","chat_id":"oc_a","create_time":"2345","msg_type":"text","sender":{"id":"cli_x","open_bot_id":"ou_bot","sender_type":"app"},"mentions":[{"id":"ou_human","name":"Human"}],"body":{"content":"{\"text\":\"reply\"}"}}]}}`), nil
			}
			if q.Get("page_token") == "older" {
				t.Fatal("读取超出最近两条的限制")
			}
			return response(r, 200, `{"code":0,"data":{"has_more":true,"page_token":"older","items":[{"message_id":"om_root","thread_id":"omt_a","chat_id":"oc_a","create_time":"1234","msg_type":"text","sender":{"id":"ou_human","sender_type":"user"},"body":{"content":"{\"text\":\"hello\"}"}}]}}`), nil
		}
		writes++
		var b map[string]any
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		if b["msg_type"] != "text" || b["content"] != `{"text":"hello"}` || b["uuid"] == "" {
			t.Errorf("wrong send body: %+v", b)
		}
		if writes == 1 && (r.URL.Path != "/open-apis/im/v1/messages" || r.URL.Query().Get("receive_id_type") != "chat_id" || b["receive_id"] != "oc_a") {
			t.Error("wrong topic request")
		}
		if writes == 2 && (r.URL.Path != "/open-apis/im/v1/messages/om_root/reply" || b["reply_in_thread"] != true) {
			t.Error("wrong reply request")
		}
		return response(r, 200, `{"code":0,"data":{"message_id":"om_sent","thread_id":"omt_a"}}`), nil
	})
	ctx := context.Background()
	history, err := c.ReadThread(ctx, "omt_a", 2)
	if err != nil || len(history) != 2 || history[0].RootMessageID != "om_root" || history[0].Timestamp != 1234 || history[0].Content != "hello" || history[1].SenderID != "ou_bot" || history[1].Mentions[0].ID != "ou_human" {
		t.Fatalf("unexpected history: %+v %v", history, err)
	}
	if _, err := c.SendTopic(ctx, "oc_a", "hello", false); !errors.Is(err, ErrSendNotAuthorized) {
		t.Fatal(err)
	}
	if _, err := c.Reply(ctx, "om_root", "hello", false); !errors.Is(err, ErrSendNotAuthorized) {
		t.Fatal(err)
	}
	if writes != 0 {
		t.Fatal("unauthorized send reached transport")
	}
	if sent, err := c.SendTopic(ctx, "oc_a", "hello", true); err != nil || sent.ThreadID != "omt_a" {
		t.Fatalf("send %v %v", sent, err)
	}
	if sent, err := c.Reply(ctx, "om_root", "hello", true); err != nil || sent.MessageID != "om_sent" {
		t.Fatalf("reply %v %v", sent, err)
	}
	if writes != 2 {
		t.Fatal(writes)
	}
}

// TestDocumentAndErrors 验证只读授权文档、wiki 解析、URL 拒绝、权限错误脱敏。
func TestDocumentAndErrors(t *testing.T) {
	var calls int
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.URL.Path {
		case "/open-apis/wiki/v2/spaces/get_node":
			if r.URL.Query().Get("token") != "Wiki1" {
				t.Error("wrong wiki token")
			}
			return response(r, 200, `{"code":0,"data":{"node":{"obj_type":"docx","obj_token":"Doc1"}}}`), nil
		case "/open-apis/docx/v1/documents/Doc1/raw_content":
			return response(r, 200, `{"code":0,"data":{"content":"document"}}`), nil
		case "/open-apis/docx/v1/documents/Denied/raw_content":
			return response(r, 403, `{"code":99991672,"msg":"fake-secret fake-token"}`), nil
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			return response(r, 404, `{"code":1}`), nil
		}
	})
	ctx := context.Background()
	for _, u := range []string{"https://team.feishu.cn/docx/Doc1", "https://team.larkoffice.com/wiki/Wiki1?from=share"} {
		if v, err := c.ReadDocument(ctx, u); err != nil || v != "document" {
			t.Fatalf("read %v %v", v, err)
		}
	}
	before := calls
	for _, u := range []string{"https://evil.example/docx/Doc1", "https://feishu.cn.evil.example/docx/Doc1", "http://team.feishu.cn/docx/Doc1", "https://team.feishu.cn:8443/docx/Doc1", "https://user@team.feishu.cn/docx/Doc1", "https://team.feishu.cn/docx/%2Fsecret", "https://team.feishu.cn/docx/../Doc1"} {
		if _, err := c.ReadDocument(ctx, u); err == nil {
			t.Errorf("accepted %s", u)
		}
	}
	if _, err := c.ListMembers(ctx, "../../auth"); err == nil {
		t.Error("accepted path injection")
	}
	if calls != before {
		t.Fatal("invalid input reached network")
	}
	_, err := c.ReadDocument(ctx, "https://team.feishu.cn/docx/Denied")
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 99991672 || strings.Contains(err.Error(), "fake-") {
		t.Fatalf("unsafe or missing error: %v", err)
	}
}

// TestDomainAndCancellation 验证配置限制、上下文取消与 SDK 网络错误脱敏。
func TestDomainAndCancellation(t *testing.T) {
	if _, err := New(Config{AppID: "id", AppSecret: "secret", Domain: "https://example.com"}); err == nil {
		t.Fatal("accepted arbitrary API domain")
	}
	if c, err := New(Config{AppID: "id", AppSecret: "secret", Domain: LarkDomain}); err != nil || c.config.BaseUrl != LarkDomain {
		t.Fatal("Lark domain not supported")
	}
	var calls atomic.Int32
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		<-r.Context().Done()
		return nil, fmt.Errorf("fake-secret fake-token")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err := c.ListGroups(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() == 0 {
		t.Fatalf("cancellation not propagated: %v; calls=%d", err, calls.Load())
	}
}

// TestReadRootThread 核验普通群首问、首次回复后解析，以及跨群拒绝。
func TestReadRootThread(t *testing.T) {
	thread := ""
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/open-apis/im/v1/messages/om_first" {
			return response(r, 200, `{"code":0,"data":{"items":[{"message_id":"om_first","thread_id":"`+thread+`","chat_id":"oc_a"}]}}`), nil
		}
		if r.URL.Path != "/open-apis/im/v1/messages" || r.URL.Query().Get("container_id") != "omt_new" {
			t.Fatalf("意外的话题请求 %s", r.URL.Path)
		}
		return response(r, 200, `{"code":0,"data":{"items":[{"message_id":"om_reply","root_id":"om_first","thread_id":"omt_new","chat_id":"oc_a"}]}}`), nil
	})
	if items, err := c.ReadRootThread(t.Context(), "oc_a", "om_first", 1); err != nil || len(items) != 1 || items[0].MessageID != "om_first" {
		t.Fatalf("首问 %v %v", items, err)
	}
	thread = "omt_new"
	if _, err := c.ReadRootThread(t.Context(), "oc_b", "om_first", 1); err == nil {
		t.Fatal("允许跨群读取")
	}
	if items, err := c.ReadRootThread(t.Context(), "oc_a", "om_first", 1); err != nil || len(items) != 1 || items[0].MessageID != "om_reply" {
		t.Fatalf("追问 %v %v", items, err)
	}
}
