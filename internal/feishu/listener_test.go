package feishu

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

const groupEventJSON = `{"schema":"2.0","header":{"event_id":"ev_1","event_type":"im.message.receive_v1","create_time":"1690000000000"},"event":{"sender":{"sender_id":{"open_id":"ou_peer"},"sender_type":"bot"},"message":{"message_id":"om_reply","root_id":"om_root","thread_id":"omt_thread","chat_id":"oc_chat","chat_type":"group","message_type":"text","create_time":"1690000000000","content":"{\"text\":\"@_user_1 hi\"}","mentions":[{"key":"@_user_1","id":{"open_id":"ou_self"},"name":"Me","mentioned_type":"bot"}]}}}`

// TestEventDispatcher 验证 SDK 解析普通群事件、身份规范化、忽略私聊和缺失字段。
func TestEventDispatcher(t *testing.T) {
	var events []Event
	d := eventDispatcher(func(_ context.Context, e Event) error { events = append(events, e); return nil })
	for _, payload := range []string{groupEventJSON, strings.Replace(groupEventJSON, `"chat_type":"group"`, `"chat_type":"p2p"`, 1), `{"schema":"2.0","header":{"event_type":"im.message.receive_v1"},"event":{}}`} {
		if _, err := d.Do(context.Background(), []byte(payload)); err != nil {
			t.Fatalf("dispatch: %v", err)
		}
	}
	if len(events) != 1 {
		t.Fatalf("unexpected dispatch count %d", len(events))
	}
	e := events[0]
	if e.MessageID != "om_reply" || e.RootMessageID != "om_root" || e.ThreadID != "omt_thread" || e.ChatID != "oc_chat" || e.SenderID != "ou_peer" || e.SenderType != "app" || e.Content != "@_user_1 hi" || e.Timestamp != 1690000000000 || len(e.Mentions) != 1 || e.Mentions[0].ID != "ou_self" || e.Mentions[0].Type != "app" {
		t.Fatalf("unexpected event %+v", e)
	}
}

// TestListenLifecycle 通过本地 TLS/WebSocket 网关运行官方 SDK，从 bootstrap 到事件 ACK、断开与重启。
func TestListenLifecycle(t *testing.T) {
	received := make(chan Event, 1)
	acknowledged := make(chan struct{}, 1)
	disconnected := make(chan struct{}, 1)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		defer func() { disconnected <- struct{}{} }()
		h := larkws.Headers{}
		h.Add(larkws.HeaderType, string(larkws.MessageTypeEvent))
		h.Add(larkws.HeaderMessageID, "msg1")
		h.Add(larkws.HeaderTraceID, "trace1")
		frame := larkws.Frame{Method: int32(larkws.FrameTypeData), Headers: h, Payload: []byte(groupEventJSON)}
		data, err := frame.Marshal()
		if err != nil {
			t.Error(err)
			return
		}
		if err := conn.WriteMessage(websocket.BinaryMessage, data); err != nil {
			t.Error(err)
			return
		}
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var reply larkws.Frame
			if reply.Unmarshal(data) == nil && reply.Method == int32(larkws.FrameTypeData) {
				if !strings.Contains(string(reply.Payload), `"code":200`) {
					t.Errorf("wrong ACK %s", reply.Payload)
				}
				acknowledged <- struct{}{}
			}
		}
	}))
	defer server.Close()
	// 仅测试 dialer 将官方域名映射到临时本地 TLS 网关，生产始终使用 SDK 默认拨号器。
	tlsConfig := server.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	tlsConfig.ServerName = server.Certificate().DNSNames[0]
	dialer := &websocket.Dialer{TLSClientConfig: tlsConfig, HandshakeTimeout: 2 * time.Second, NetDialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
	}}
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != larkws.GenEndpointUri || r.Method != "POST" {
			t.Error("wrong bootstrap request")
		}
		return response(r, 200, `{"code":0,"data":{"URL":"wss://msg-frontier.feishu.cn:443/ws?device_id=test&service_id=1","ClientConfig":{"ReconnectCount":0,"PingInterval":3600}}}`), nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- c.listen(ctx, func(_ context.Context, e Event) error { received <- e; return nil }, larkws.WithWebSocketDialer(dialer))
	}()
	select {
	case e := <-received:
		if e.MessageID != "om_reply" {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("event not received")
	}
	select {
	case <-acknowledged:
	case <-time.After(5 * time.Second):
		t.Fatal("event ACK not received")
	}
	if err := c.Listen(ctx, func(context.Context, Event) error { return nil }); err == nil {
		t.Fatal("second listener started")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("listener did not cancel")
	}
	select {
	case <-disconnected:
	case <-time.After(5 * time.Second):
		t.Fatal("socket not disconnected")
	}
	if c.listening.Load() {
		t.Fatal("listener still marked running")
	}
}

// TestListenRejectsExternalEndpoint 确认恶意或错误的 bootstrap URL 在 SDK 拨号前拒绝，错误不含凭证。
func TestListenRejectsExternalEndpoint(t *testing.T) {
	for _, endpoint := range []string{"wss://example.com/ws?ticket=fake-secret", "ws://msg-frontier.feishu.cn/ws", "wss://feishu.cn.example.com/ws"} {
		c := mockClient(t, func(r *http.Request) (*http.Response, error) {
			return response(r, 200, `{"code":0,"data":{"URL":"`+endpoint+`","ClientConfig":{"PingInterval":3600}}}`), nil
		})
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := c.Listen(ctx, func(context.Context, Event) error { return nil })
		cancel()
		if err == nil || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "fake-secret") {
			t.Fatalf("unsafe endpoint result: %v", err)
		}
	}
}
