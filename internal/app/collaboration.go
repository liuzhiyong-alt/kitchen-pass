package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"strings"
	"sync"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Collaboration 将本机 MCP 工具连接至已配置的团队与明确获准的飞书操作。
type Collaboration struct {
	Config    *config.Manager
	Store     *store.Store
	Services  *Services
	Approvals *Approvals
	mu        sync.Mutex
	approved  map[context.Context]sendPlan
	Notify    func()
}

type sendPlan struct{ chatID, rootID, threadID, content, title, target, appID string }

// ListColleagues 返回脱敏团队通讯录。
func (b *Collaboration) ListColleagues(_ context.Context, _ mcpserver.ListColleaguesRequest) (mcpserver.ListColleaguesResult, error) {
	f := b.Config.Snapshot().Feishu
	return mcpserver.ListColleaguesResult{Colleagues: f.Colleagues, AllowedGroups: f.AllowedGroups}, nil
}

// AuthorizeSend 先解析出真实群、成员和正文，再交由本地界面审批；授权仅绑定本次 MCP 请求上下文。
func (b *Collaboration) AuthorizeSend(ctx context.Context, req mcpserver.SendRequest) error {
	if b.Approvals == nil {
		return errors.New("未配置本地审批")
	}
	plan, err := b.prepare(ctx, req)
	if err != nil {
		return err
	}
	if err = b.Approvals.Await(ctx, plan.target, plan.content); err != nil {
		return err
	}
	b.mu.Lock()
	if b.approved == nil {
		b.approved = map[context.Context]sendPlan{}
	}
	b.approved[ctx] = plan
	b.mu.Unlock()
	context.AfterFunc(ctx, func() { b.mu.Lock(); delete(b.approved, ctx); b.mu.Unlock() })
	return nil
}

// prepare 将用户参数转换为获准发送的固定目的地和安全文本；不接受任意群或 @all。
func (b *Collaboration) prepare(ctx context.Context, req mcpserver.SendRequest) (sendPlan, error) {
	c := b.Config.Snapshot()
	s := b.Config.Secrets()
	if s.AppID == "" || s.AppSecret == "" {
		return sendPlan{}, errors.New("未配置飞书应用")
	}
	p := sendPlan{appID: s.AppID}
	if req.Ask != nil {
		r := req.Ask
		p.chatID = r.ChatID
		if p.chatID == "" {
			for _, g := range c.Feishu.AllowedGroups {
				if g.Enabled {
					if p.chatID != "" {
						return p, errors.New("请指定协作群")
					}
					p.chatID = g.ID
				}
			}
		}
		mentions, err := mentionText(c.Feishu.Colleagues, r.Colleagues, false)
		if err != nil {
			return p, err
		}
		p.title = r.Title
		p.content = mentions + "\n" + html.EscapeString(r.Title) + "\n" + html.EscapeString(r.Question)
		for _, link := range r.DocURLs {
			p.content += "\n" + html.EscapeString(link)
		}
	} else if req.Reply != nil {
		r := req.Reply
		t, err := b.Store.GetThread(ctx, r.ThreadID)
		if err != nil {
			return p, err
		}
		p.threadID = t.FeishuThreadID
		p.rootID = t.RootMessageID
		p.chatID = t.ChatID
		p.title = t.TopicTitle
		bots, err := mentionText(c.Feishu.Colleagues, r.MentionColleagues, false)
		if err != nil {
			return p, err
		}
		humans, err := mentionText(c.Feishu.Colleagues, r.MentionHumans, true)
		if err != nil {
			return p, err
		}
		p.content = bots + humans + "\n" + html.EscapeString(r.Content)
	} else {
		return p, errors.New("无效发送请求")
	}
	for _, g := range c.Feishu.AllowedGroups {
		if g.Enabled && g.ID == p.chatID {
			p.target = fmt.Sprintf("%s (%s) · %s", g.Name, g.ID, p.title)
			return p, nil
		}
	}
	return p, errors.New("目标群不在白名单")
}

// mentionText 只允许明确映射的唯一成员与合法 open_id，禁止用户正文伪造标签。
func mentionText(members []config.Colleague, names []string, human bool) (string, error) {
	var out strings.Builder
	for _, name := range names {
		var id string
		matches := 0
		for _, m := range members {
			matched := m.Name == name || m.ID == name || m.BotName == name
			for _, alias := range m.Aliases {
				matched = matched || alias == name
			}
			if matched {
				matches++
				id = m.BotOpenID
				if human {
					id = m.UserOpenID
				}
			}
		}
		if matches != 1 || !validOpenID(id) {
			return "", errors.New("成员不存在、身份不明确或映射无效")
		}
		fmt.Fprintf(&out, "<at user_id=\"%s\"></at> ", id)
	}
	return out.String(), nil
}

// validOpenID 限制提及标签的语法及身份类型。
func validOpenID(id string) bool {
	if !strings.HasPrefix(id, "ou_") {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

// consume 消费已审批的请求，配置变化或取消后拒绝实际发送。
func (b *Collaboration) consume(ctx context.Context, req mcpserver.SendRequest) (sendPlan, error) {
	b.mu.Lock()
	approved, ok := b.approved[ctx]
	delete(b.approved, ctx)
	b.mu.Unlock()
	if !ok || ctx.Err() != nil {
		return sendPlan{}, errors.New("需要本地审批")
	}
	plan, err := b.prepare(ctx, req)
	if err != nil || plan != approved {
		return sendPlan{}, errors.New("发送目标或配置已变化")
	}
	return plan, nil
}

// AskColleague 经一次性确认后创建飞书话题，并持久化本地映射。
func (b *Collaboration) AskColleague(ctx context.Context, r mcpserver.AskColleagueRequest) (mcpserver.AskColleagueResult, error) {
	p, err := b.consume(ctx, mcpserver.SendRequest{Ask: &r})
	if err != nil {
		return mcpserver.AskColleagueResult{}, err
	}
	client, err := b.Services.Client()
	if err != nil {
		return mcpserver.AskColleagueResult{}, err
	}
	event, err := client.SendTopic(ctx, p.chatID, p.content, true)
	if err != nil {
		return mcpserver.AskColleagueResult{}, err
	}
	if event.ThreadID == "" {
		return mcpserver.AskColleagueResult{}, errors.New("飞书未返回话题 ID，请在群内核对已发送消息")
	}
	if err = b.Store.UpsertThread(ctx, store.ThreadMapping{FeishuThreadID: event.ThreadID, RootMessageID: event.RootMessageID, ChatID: p.chatID, TopicTitle: p.title, Status: store.StatusDone}); err != nil {
		return mcpserver.AskColleagueResult{}, err
	}
	if _, err = b.Store.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: event.ThreadID, FeishuMsgID: event.MessageID, Role: store.RoleSelfAI, SenderName: b.Config.Snapshot().Feishu.BotName, Content: event.Content, CreatedAt: event.Timestamp}); err != nil {
		return mcpserver.AskColleagueResult{}, err
	}
	b.changed()
	return mcpserver.AskColleagueResult{FeishuThreadID: event.ThreadID, URL: "https://applink.feishu.cn/client/message/link?messageId=" + url.QueryEscape(event.MessageID)}, nil
}

// ReadThread 只允许已记录且仍在允许群中的话题；从飞书读取最新记录。
func (b *Collaboration) ReadThread(ctx context.Context, r mcpserver.ReadThreadRequest) (mcpserver.ReadThreadResult, error) {
	t, err := b.Store.GetThread(ctx, r.ThreadID)
	if err != nil {
		return mcpserver.ReadThreadResult{}, err
	}
	c := b.Config.Snapshot()
	allowed := false
	for _, g := range c.Feishu.AllowedGroups {
		allowed = allowed || g.Enabled && g.ID == t.ChatID
	}
	if !allowed {
		return mcpserver.ReadThreadResult{}, errors.New("话题不在白名单")
	}
	client, err := b.Services.Client()
	if err != nil {
		return mcpserver.ReadThreadResult{}, err
	}
	events, err := client.ReadThread(ctx, r.ThreadID, r.Limit)
	if err != nil {
		return mcpserver.ReadThreadResult{}, err
	}
	out := mcpserver.ReadThreadResult{ThreadID: r.ThreadID, Messages: []mcpserver.ThreadMessage{}}
	for _, event := range events {
		if event.ChatID != "" && event.ChatID != t.ChatID {
			return mcpserver.ReadThreadResult{}, errors.New("话题群不匹配")
		}
		role := store.RolePeerHuman
		if event.SenderType == "app" {
			role = store.RolePeerAI
			if event.SenderID == c.Feishu.BotOpenID {
				role = store.RoleSelfAI
			}
		}
		out.Messages = append(out.Messages, mcpserver.ThreadMessage{TopicMessage: store.TopicMessage{FeishuThreadID: r.ThreadID, FeishuMsgID: event.MessageID, Role: role, SenderName: event.SenderName, Content: event.Content, CreatedAt: event.Timestamp}})
	}
	return out, nil
}

// ReplyThread 经一次性授权后向原话题回复，绝不自动追加提问。
func (b *Collaboration) ReplyThread(ctx context.Context, r mcpserver.ReplyThreadRequest) (mcpserver.ReplyThreadResult, error) {
	p, err := b.consume(ctx, mcpserver.SendRequest{Reply: &r})
	if err != nil {
		return mcpserver.ReplyThreadResult{}, err
	}
	client, err := b.Services.Client()
	if err != nil {
		return mcpserver.ReplyThreadResult{}, err
	}
	event, err := client.Reply(ctx, p.rootID, p.content, true)
	if err != nil {
		return mcpserver.ReplyThreadResult{}, err
	}
	_, err = b.Store.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: p.threadID, FeishuMsgID: event.MessageID, Role: store.RoleSelfAI, SenderName: b.Config.Snapshot().Feishu.BotName, Content: event.Content, CreatedAt: event.Timestamp})
	if err != nil {
		return mcpserver.ReplyThreadResult{}, err
	}
	b.changed()
	return mcpserver.ReplyThreadResult{FeishuThreadID: p.threadID, MessageID: event.MessageID}, nil
}

// changed 通知话题界面刷新。
func (b *Collaboration) changed() {
	if b.Notify != nil {
		b.Notify()
	}
}
