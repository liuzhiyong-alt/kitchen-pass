package app

import (
	"context"
	"errors"
	"fmt"
	"html"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
)

// BridgeMessenger 将桥接器的固定原话题回复交由本机用户确认，不解析外部内容中的控制信息。
type BridgeMessenger struct{ Collaboration *Collaboration }

// replyText 仅为经过本地通讯录验证的人类身份生成提及标签。
func replyText(r bridge.Reply) (string, error) {
	var out strings.Builder
	for _, id := range r.MentionUserIDs {
		if !validOpenID(id) {
			return "", errors.New("无效用户身份")
		}
		fmt.Fprintf(&out, "<at user_id=\"%s\"></at> ", id)
	}
	out.WriteString(html.EscapeString(r.Content))
	return out.String(), nil
}

// Approve 在本机展示原话题根消息和完整内容，确认后才允许桥接器发送。
func (m BridgeMessenger) Approve(ctx context.Context, r bridge.Reply) (bool, error) {
	text, err := replyText(r)
	if err != nil {
		return false, err
	}
	err = m.Collaboration.Approvals.Await(ctx, fmt.Sprintf("话题 %s · 群 %s · 根消息 %s", r.ThreadID, r.ChatID, r.RootMessageID), text)
	return err == nil, err
}

// SendReply 只发送到桥接器已确认的原始话题位置。桥接器负责一次性审批及发送前再次校验状态。
func (m BridgeMessenger) SendReply(ctx context.Context, r bridge.Reply) (string, error) {
	text, err := replyText(r)
	if err != nil {
		return "", err
	}
	topic, err := m.Collaboration.Store.GetThread(ctx, r.ThreadID)
	if err != nil || topic.ChatID != r.ChatID || topic.RootMessageID != r.RootMessageID {
		return "", errors.New("话题位置已变化")
	}
	client, err := m.Collaboration.Services.Client()
	if err != nil {
		return "", err
	}
	event, err := client.Reply(ctx, r.RootMessageID, text, true)
	return event.MessageID, err
}
