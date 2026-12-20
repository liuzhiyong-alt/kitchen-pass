package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// BridgeMessenger 只发送已审核的原话题回复，目标由可信事件决定。
type BridgeMessenger struct{ Collaboration *Collaboration }

// replyPlan 在审批前及发送前分别解析应用身份、允许群和可读提及。
func (m BridgeMessenger) replyPlan(ctx context.Context, r bridge.Reply) (sendPlan, error) {
	b := m.Collaboration
	cfg := b.Config.Snapshot()
	if r.AppID == "" || b.Config.Secrets().AppID != r.AppID || cfg.Mode != config.ModeFull || !cfg.Listening || !cfg.Processing.Enabled {
		return sendPlan{}, errors.New("当前应用或监听状态不允许发送")
	}
	topic, err := b.Store.GetThread(ctx, r.ThreadID)
	if err != nil || topic.ChatID != r.ChatID || topic.RootMessageID != r.RootMessageID || topic.Status == store.StatusPaused || topic.Status == store.StatusDone {
		return sendPlan{}, errors.New("话题位置或处理状态已变化")
	}
	scope, ask := discussionTarget(cfg, r)
	var out strings.Builder
	trusted := scope.Peer != "" && cfg.Trusts(r.AppID, r.ChatID, scope.Peer)
	// 可信协作的最终反馈也要送达对端。旧版或普通单次确认不改变原有发送范围。
	if ask || trusted {
		fmt.Fprintf(&out, "<at user_id=\"%s\">%s</at> ", scope.Peer, plainFeishuText(scope.Name))
	}
	for _, id := range r.MentionUserIDs {
		name := ""
		for _, member := range cfg.Feishu.Colleagues {
			if member.UserOpenID == id {
				if name != "" {
					return sendPlan{}, errors.New("提及身份不唯一")
				}
				name = member.Name
			}
		}
		if !validOpenID(id) || name == "" {
			return sendPlan{}, errors.New("提及身份无效")
		}
		fmt.Fprintf(&out, "<at user_id=\"%s\">%s</at> ", id, plainFeishuText(name))
	}
	out.WriteString(plainFeishuText(r.Content))
	for _, g := range cfg.Feishu.AllowedGroups {
		if g.Enabled && g.ID == r.ChatID {
			return sendPlan{
				autoReply: cfg.Processing.AutoReplyConfirmed && r.HumanMessageID != "",
				trusted:   trusted, first: topic.ConsecutiveBotTurns == 1, scope: scope, ask: ask, limit: cfg.Guard.MaxBotTurns,
				appID: r.AppID, botID: cfg.Feishu.BotOpenID, threadID: r.ThreadID, rootID: r.RootMessageID, chatID: r.ChatID,
				title: topic.TopicTitle, content: out.String(), target: fmt.Sprintf("%s (%s) · 根消息 %s", g.Name, g.ID, r.RootMessageID),
			}, nil
		}
	}
	return sendPlan{}, errors.New("群授权已变化")
}

// Approve 在本机核对完整目标和正文；仅超时且未发出的普通草稿支持重审。
func (m BridgeMessenger) Approve(ctx context.Context, r bridge.Reply) (bool, error) {
	plan, err := m.replyPlan(ctx, r)
	if err != nil {
		return false, err
	}
	b := m.Collaboration
	var retry func(context.Context) error
	if !r.Guard {
		cfg := b.Config.Snapshot()
		// 已持久化的 T3 草稿前一条才是本轮入站消息。
		limit := 1
		if r.DraftID != 0 {
			limit = 2
		}
		messages, e := b.Store.ListTopicMessages(ctx, r.ThreadID, limit)
		if e == nil && len(messages) == limit && (r.DraftID == 0 || messages[1].ID == r.DraftID) {
			// 自动处理只覆盖本轮真人提问后紧邻的未发送草稿，不扩大机器人讨论或重审授权。
			if plan.autoReply && matchesHumanDraft(r, messages) {
				plan.approvalID = rand.Text()
				err = b.bindApproval(ctx, plan)
				return err == nil, err
			}
			source := messages[0].ID
			retry = func(parent context.Context) error { return m.retryDraft(parent, r, cfg, source) }
		}
	}
	err = m.authorize(ctx, plan, retry)
	return err == nil, err
}

// matchesHumanDraft 核对飞书来源、草稿身份及正文，拒绝附带额外提及的回复。
func matchesHumanDraft(r bridge.Reply, messages []store.TopicMessage) bool {
	if len(messages) != 2 || r.PeerBot != "" || r.Guard || len(r.MentionUserIDs) != 0 || r.HumanMessageID == "" {
		return false
	}
	source, draft := messages[0], messages[1]
	return (source.Role == store.RoleSelfHuman || source.Role == store.RolePeerHuman) && source.FeishuMsgID == r.HumanMessageID &&
		draft.ID == r.DraftID && draft.Role == store.RoleSelfAI && draft.FeishuMsgID == "" && draft.Content == "[未发送] "+r.Content
}

// authorize 每次审核都生成独立编号，原编号不可重复批准。
func (m BridgeMessenger) authorize(ctx context.Context, p sendPlan, retry func(context.Context) error) error {
	b := m.Collaboration
	p.approvalID = rand.Text()
	draft := Approval{ThreadID: p.threadID, ID: p.approvalID, Target: p.target, Content: p.content, Title: p.title, Mentions: mentionLabels(p.content), scope: p.scope, limit: p.limit}
	if p.scope.Peer != "" && retry != nil {
		if grant := b.Approvals.discussionID(p.scope, ""); grant != "" {
			p.grant = grant
			return b.bindApproval(ctx, p)
		}
		// 仅第一轮按已确认的本机信任启动。停止或过期后，后续消息不得重新打开授权。
		if p.trusted && p.first && b.Approvals.startTrusted(p) {
			p.grant = p.approvalID
			return b.bindApproval(ctx, p)
		}
		if p.ask && p.limit > 1 {
			draft.DiscussionPeer = p.scope.Name
		}
	}
	if err := b.Approvals.await(ctx, draft, retry); err != nil {
		if draft.DiscussionPeer != "" {
			b.Approvals.StopDiscussion(draft.ID)
		}
		return err
	}
	if retry != nil && b.Approvals.discussionID(p.scope, p.approvalID) == p.approvalID {
		p.grant = p.approvalID
	}
	return b.bindApproval(ctx, p)
}

// SendReply 按当前配置重新生成计划；即使平台返回不明也不重复发送。
func (m BridgeMessenger) SendReply(ctx context.Context, r bridge.Reply) (string, error) {
	b := m.Collaboration
	plan, err := m.replyPlan(ctx, r)
	p, err := b.takeApproval(ctx, plan, err)
	if err != nil {
		return "", err
	}
	if p.grant != "" && !b.Approvals.consumeDiscussion(p) {
		b.Approvals.record(p.approvalID, "cancelled", nil)
		return "", errors.New("连续讨论已停止或过期")
	}
	client, err := b.client(p.appID)
	if err != nil {
		if p.grant != "" {
			b.Approvals.StopDiscussion(p.grant)
		}
		b.Approvals.record(p.approvalID, "failed", nil)
		return "", err
	}
	b.Approvals.record(p.approvalID, "sending", nil)
	event, err := client.Reply(ctx, p.rootID, p.content, true)
	if p.grant != "" && (err != nil || event.MessageID == "") {
		b.Approvals.StopDiscussion(p.grant)
	}
	b.Approvals.delivered(p.approvalID, event.MessageID)
	return event.MessageID, err
}

// retryDraft 仅重审仍位于原始入站消息之后的未发送草稿；新消息、换绑或已有回执均禁止重试。
func (m BridgeMessenger) retryDraft(parent context.Context, r bridge.Reply, before config.Config, source int64) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	b := m.Collaboration
	// 重试收尾时核对末条消息。原地更新草稿保留守卫 ID，追加回执则改用新 ID。
	var last int64
	valid := func() bool {
		now := b.Config.Snapshot()
		if now.Processing != before.Processing || !reflect.DeepEqual(now.Feishu, before.Feishu) {
			return false
		}
		items, err := b.Store.ListTopicMessages(ctx, r.ThreadID, 3)
		if len(items) == 3 {
			last = items[2].ID
		}
		return err == nil && len(items) == 3 && items[0].ID == source && (r.DraftID == 0 || items[1].ID == r.DraftID) && items[1].Role == store.RoleSelfAI && items[1].FeishuMsgID == "" && items[1].Content == "[未发送] "+r.Content && items[2].Role == store.RoleGuard
	}
	p, err := m.replyPlan(ctx, r)
	if err != nil || !valid() {
		return errors.New("草稿已失效")
	}
	if err = m.authorize(ctx, p, nil); err != nil {
		return err
	}
	if !valid() {
		return errors.New("草稿已更新")
	}
	id, err := m.SendReply(ctx, r)
	if err != nil || id == "" {
		return errors.New("请到原话题核对回执")
	}
	if r.DraftID != 0 {
		err = b.Store.MarkDraftSent(ctx, r.ThreadID, r.DraftID, id, r.Content)
	} else {
		last, err = b.Store.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: r.ThreadID, FeishuMsgID: id, Role: store.RoleSelfAI, SenderName: before.Feishu.BotName, Content: r.Content})
	}
	if err == nil {
		err = b.Store.FinishRetry(ctx, r.ThreadID, last, r.Content)
	}
	b.changed()
	return err
}
