package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	larkevent "github.com/larksuite/oapi-sdk-go/v3/event"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

// Listen 阻塞直到 SDK 长连接停止；取消 ctx 会关闭连接和重连任务。
// onEvent 由 SDK 并发调用，须线程安全且立即返回（只做过滤/投递队列），不能等待业务执行完成。
func (c *Client) Listen(ctx context.Context, onEvent func(context.Context, Event) error) error {
	return c.listen(ctx, onEvent)
}

// ListenWithStatus 额外提供实际 WebSocket 生命周期状态，不把长连接启动尝试误报为在线。
func (c *Client) ListenWithStatus(ctx context.Context, onEvent func(context.Context, Event) error, onStatus func(bool)) error {
	if onStatus == nil {
		return c.Listen(ctx, onEvent)
	}
	return c.listen(ctx, onEvent, larkws.WithOnReady(func() { onStatus(true) }), larkws.WithOnReconnected(func() { onStatus(true) }), larkws.WithOnReconnecting(func() { onStatus(false) }), larkws.WithOnDisconnected(func() { onStatus(false) }))
}

// listen 构造独立长连接；包内测试可注入 SDK dialer，无须访问真实平台。
func (c *Client) listen(ctx context.Context, onEvent func(context.Context, Event) error, options ...larkws.ClientOption) error {
	if onEvent == nil {
		return errors.New("feishu: event handler required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !c.listening.CompareAndSwap(false, true) {
		return errors.New("feishu: listener already running")
	}
	defer c.listening.Store(false)
	opts := []larkws.ClientOption{larkws.WithDomain(c.config.BaseUrl), larkws.WithLogger(quietLogger{}), larkws.WithHttpClient(bootstrapClient{c.http}), larkws.WithEventHandler(eventDispatcher(onEvent))}
	ws := larkws.NewClient(c.config.AppId, c.config.AppSecret, append(opts, options...)...)
	err := ws.Start(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("feishu: websocket listener failed")
	}
	return nil
}

// eventDispatcher 使用 SDK 官方事件解析器，仅转发群消息，并避免回调错误原文进入 SDK 日志。
func eventDispatcher(onEvent func(context.Context, Event) error) *dispatcher.EventDispatcher {
	d := dispatcher.NewEventDispatcher("", "")
	d.InitConfig(larkevent.WithLogger(quietLogger{}))
	return d.OnP2MessageReceiveV1(func(ctx context.Context, raw *larkim.P2MessageReceiveV1) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if raw == nil || raw.Event == nil || raw.Event.Message == nil || raw.Event.Sender == nil {
			return nil
		}
		m, s := raw.Event.Message, raw.Event.Sender
		if str(m.ChatType) != "group" || str(m.MessageId) == "" || str(m.ChatId) == "" {
			return nil
		}
		e := baseEvent(str(m.MessageId), str(m.ThreadId), str(m.RootId), str(m.ChatId), str(m.MessageType), str(m.CreateTime))
		e.ChatType = str(m.ChatType)
		e.SenderType = senderType(str(s.SenderType))
		e.SenderID = openID(s.SenderId)
		e.Content = messageContent(e.MessageType, str(m.Content))
		for _, v := range m.Mentions {
			if v != nil {
				e.Mentions = append(e.Mentions, Mention{ID: openID(v.Id), Key: str(v.Key), Name: str(v.Name), Type: senderType(str(v.MentionedType))})
			}
		}
		if e.SenderID == "" {
			return nil
		}
		if err := onEvent(ctx, e); err != nil {
			return errors.New("feishu: event handler failed")
		}
		return nil
	})
}

// openID 优先使用 open_id，其他 ID 不与 open_id 混用。
func openID(id *larkim.UserId) string {
	if id == nil {
		return ""
	}
	return str(id.OpenId)
}

// bootstrapClient 检查官方 SDK 取得的连接端点；不允许跳转至任意外部 WebSocket URL。
type bootstrapClient struct{ http *http.Client }

// Do 读取并校验 bootstrap 正常响应，再将相同响应交还 SDK。
func (b bootstrapClient) Do(req *http.Request) (*http.Response, error) {
	resp, err := b.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024+1))
	if err != nil {
		return nil, err
	}
	invalid := larkws.NewClientError(400, "invalid websocket endpoint")
	if len(raw) > 1024*1024 {
		return nil, invalid
	}
	var result larkws.EndpointResp
	if json.Unmarshal(raw, &result) != nil {
		return nil, invalid
	}
	if result.Code == 0 {
		if result.Data == nil || result.Data.ClientConfig == nil {
			return nil, invalid
		}
		u, err := url.Parse(result.Data.Url)
		if err != nil || u.Scheme != "wss" || u.User != nil || u.Port() != "" && u.Port() != "443" || !officialHost(u.Hostname()) {
			return nil, invalid
		}
	}
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	return resp, nil
}
