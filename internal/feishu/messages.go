package feishu

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// Mention 记录被 @ 的成员；ID 为 open_id（@all 为 all）。
type Mention struct {
	ID   string `json:"id"`
	Key  string `json:"key"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// Event 是历史消息与长连接事件共用的模型，Timestamp 为 Unix 毫秒。
// ThreadID 为空表示飞书未分配话题；RootMessageID 对根消息等于 MessageID。
type Event struct {
	MessageID     string    `json:"message_id"`
	ThreadID      string    `json:"thread_id"`
	RootMessageID string    `json:"root_message_id"`
	ChatID        string    `json:"chat_id"`
	ChatType      string    `json:"chat_type"`
	SenderID      string    `json:"sender_id"`
	SenderName    string    `json:"sender_name,omitempty"`
	SenderType    string    `json:"sender_type"`
	Content       string    `json:"content"`
	MessageType   string    `json:"message_type"`
	Mentions      []Mention `json:"mentions"`
	Timestamp     int64     `json:"timestamp"`
}

// ReadThread 按时间升序返回话题消息；limit=0 读取全部，正数读取最近记录，不接受消息 ID 替代话题 ID。
func (c *Client) ReadThread(ctx context.Context, threadID string, limit int) ([]Event, error) {
	if !validID(threadID) || strings.HasPrefix(threadID, "om_") || limit < 0 {
		return nil, errors.New("feishu: invalid thread ID or limit")
	}
	size := 50
	if limit > 0 && limit < size {
		size = limit
	}
	order := "ByCreateTimeAsc"
	if limit > 0 {
		order = "ByCreateTimeDesc"
	}
	q := url.Values{"container_id_type": {"thread"}, "container_id": {threadID}, "sort_type": {order}, "page_size": {strconv.Itoa(size)}, "with_sender_name": {"true"}}
	result, err := collectPages(ctx, q, limit, func(ctx context.Context, q url.Values) (page[Event], error) {
		var r struct {
			Data page[*larkim.Message] `json:"data"`
		}
		err := c.call(ctx, "read thread", http.MethodGet, "/open-apis/im/v1/messages", q, nil, &r)
		p := page[Event]{HasMore: r.Data.HasMore, PageToken: r.Data.PageToken}
		for _, m := range r.Data.Items {
			if m != nil && (m.Deleted == nil || !*m.Deleted) {
				p.Items = append(p.Items, historyEvent(m))
			}
		}
		return p, err
	})
	if limit > 0 {
		slices.Reverse(result)
	}
	return result, err
}

// SendTopic 向指定群发送根消息；调用方必须确认本地发送授权。话题群会由飞书分配 thread_id。
func (c *Client) SendTopic(ctx context.Context, chatID, content string, authorized bool) (Event, error) {
	if !authorized {
		return Event{}, ErrSendNotAuthorized
	}
	if !validID(chatID) || strings.TrimSpace(content) == "" {
		return Event{}, errors.New("feishu: invalid chat ID or content")
	}
	e, err := c.send(ctx, "send topic", "/open-apis/im/v1/messages", url.Values{"receive_id_type": {"chat_id"}}, map[string]any{"receive_id": chatID}, content)
	if err == nil && e.ChatID == "" {
		e.ChatID = chatID
	}
	return e, err
}

// Reply 在指定根消息所在线程回复，必须提供根消息 ID 而非 thread_id，且获得本地授权。
func (c *Client) Reply(ctx context.Context, rootMessageID, content string, authorized bool) (Event, error) {
	if !authorized {
		return Event{}, ErrSendNotAuthorized
	}
	if !validID(rootMessageID) || strings.HasPrefix(rootMessageID, "omt_") || strings.TrimSpace(content) == "" {
		return Event{}, errors.New("feishu: invalid root message ID or content")
	}
	e, err := c.send(ctx, "reply", "/open-apis/im/v1/messages/"+rootMessageID+"/reply", nil, map[string]any{"reply_in_thread": true}, content)
	if err == nil && e.RootMessageID == e.MessageID {
		e.RootMessageID = rootMessageID
	}
	return e, err
}

// ErrSendNotAuthorized 表示调用方尚未确认发送，确保默认零写入。
var ErrSendNotAuthorized = errors.New("feishu: explicit local send authorization required")

// send 序列化飞书文本消息，支持调用方拼装好的 @ 标签，不负责自动发送或重试业务逻辑。
func (c *Client) send(ctx context.Context, op, path string, q url.Values, body map[string]any, content string) (Event, error) {
	encoded, _ := json.Marshal(map[string]string{"text": content})
	body["msg_type"] = "text"
	body["content"] = string(encoded)
	// SDK 对网络失败可能重试，uuid 保证同一次调用最多发送一条消息。
	body["uuid"] = rand.Text()
	var r struct {
		Data *larkim.Message `json:"data"`
	}
	if err := c.call(ctx, op, http.MethodPost, path, q, body, &r); err != nil {
		return Event{}, err
	}
	if r.Data == nil || str(r.Data.MessageId) == "" {
		return Event{}, errors.New("feishu: missing sent message ID")
	}
	e := historyEvent(r.Data)
	if r.Data.Body == nil {
		e.Content = content
	}
	if e.MessageType == "" {
		e.MessageType = "text"
	}
	return e, nil
}

// historyEvent 将 OpenAPI 消息转成统一事件模型，优先用 bot 的 open_id 表示机器人。
func historyEvent(m *larkim.Message) Event {
	e := baseEvent(str(m.MessageId), str(m.ThreadId), str(m.RootId), str(m.ChatId), str(m.MsgType), str(m.CreateTime))
	if m.Sender != nil {
		e.SenderID = str(m.Sender.Id)
		if str(m.Sender.OpenBotId) != "" {
			e.SenderID = str(m.Sender.OpenBotId)
		}
		e.SenderName = str(m.Sender.SenderName)
		e.SenderType = senderType(str(m.Sender.SenderType))
	}
	if m.Body != nil {
		e.Content = messageContent(e.MessageType, str(m.Body.Content))
	}
	for _, v := range m.Mentions {
		if v != nil {
			e.Mentions = append(e.Mentions, Mention{ID: str(v.Id), Key: str(v.Key), Name: str(v.Name)})
		}
	}
	return e
}

// baseEvent 统一处理根消息和时间戳，不把消息 ID 误用为飞书 thread_id。
func baseEvent(id, thread, root, chat, kind, created string) Event {
	if root == "" {
		root = id
	}
	ts, _ := strconv.ParseInt(created, 10, 64)
	return Event{MessageID: id, ThreadID: thread, RootMessageID: root, ChatID: chat, MessageType: kind, Timestamp: ts}
}

// str 安全读取 SDK 可空字段。
func str(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// senderType 将 SDK 的 bot/app 统一为业务使用的 app。
func senderType(v string) string {
	if v == "bot" {
		return "app"
	}
	return v
}

// messageContent 解开 text 消息的 JSON 壳；其他类型保留 JSON，避免丢失富文本/链接信息。
func messageContent(kind, raw string) string {
	if kind == "text" {
		var v struct {
			Text *string `json:"text"`
		}
		if json.Unmarshal([]byte(raw), &v) == nil && v.Text != nil {
			return *v.Text
		}
	}
	return raw
}

// ReadRootThread 核对普通群根消息归属，再使用飞书实际分配的话题 ID 查询历史。
func (c *Client) ReadRootThread(ctx context.Context, chatID, root string, limit int) ([]Event, error) {
	if !validID(root) || !strings.HasPrefix(root, "om_") || chatID == "" || limit < 0 {
		return nil, errors.New("飞书根消息参数无效")
	}
	var r struct {
		Data page[*larkim.Message] `json:"data"`
	}
	if err := c.call(ctx, "read root", http.MethodGet, "/open-apis/im/v1/messages/"+root, nil, nil, &r); err != nil {
		return nil, err
	}
	if len(r.Data.Items) != 1 || r.Data.Items[0] == nil {
		return nil, errors.New("飞书根消息不可用")
	}
	m := r.Data.Items[0]
	e := historyEvent(m)
	if e.MessageID != root || e.RootMessageID != root || e.ChatID != chatID || (m.Deleted != nil && *m.Deleted) {
		return nil, errors.New("飞书根消息已删除或与当前群不匹配")
	}
	// 尚无回复时根消息就是全部历史，禁止将 om_ 作为平台话题 ID 传入。
	if e.ThreadID == "" {
		return []Event{e}, nil
	}
	return c.ReadThread(ctx, e.ThreadID, limit)
}
