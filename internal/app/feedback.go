package app

import (
	"context"
	"strings"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// waitFeedback 仅查本地已确认入站和原话题发送回执。等待结束不会重新发送已成功的问题。
func (b *Collaboration) waitFeedback(parent context.Context, p sendPlan, event feishu.Event, seconds int, out *mcpserver.AskColleagueResult) {
	out.Status = "waiting"
	prefix := `<at user_id="`
	peer, _, ok := strings.Cut(strings.TrimPrefix(p.content, prefix), `"`)
	if !ok || !validOpenID(peer) {
		return
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(seconds)*time.Second)
	defer cancel()
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		if !b.Config.Snapshot().Trusts(p.appID, p.chatID, peer) || b.Config.Secrets().AppID != p.appID {
			out.Status = "manual"
			return
		}
		topic, err := b.Store.GetThread(ctx, event.ThreadID)
		if err != nil || topic.RootMessageID != event.MessageID || topic.ChatID != p.chatID {
			return
		}
		items, err := b.Store.ListTopicMessages(ctx, event.ThreadID, 32)
		if err != nil {
			return
		}
		for _, m := range items {
			if m.FeishuMsgID == "" || m.FeishuMsgID == event.MessageID || (!strings.HasPrefix(m.Content, "【反馈】") && !strings.HasPrefix(m.Content, "【结论】")) {
				continue
			}
			if m.Role == store.RolePeerAI {
				source, err := b.Store.GetProcessedMessage(ctx, m.FeishuMsgID)
				if err != nil || source.SenderType != "app" || source.SenderID != peer || source.FeishuThreadID != event.ThreadID {
					continue
				}
			} else if m.Role != store.RoleSelfAI {
				continue
			}
			out.Status, out.Feedback, out.MessageID = "received", m.Content, m.FeishuMsgID
			return
		}
		if topic.Status == store.StatusPaused || topic.Status == store.StatusDone || topic.Status == store.StatusError || topic.Status == store.StatusEscalated {
			out.Status = topic.Status
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
