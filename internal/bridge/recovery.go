package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// dispatching 表示已领取但尚未确认 T3 轮次，不能假设提交失败。
const dispatching = "dispatching"

// pendingTurn 只记录恢复原轮所需的身份与截止时间，不复制提问正文、提示词或凭证。
type pendingTurn struct {
	MessageID, SenderID, SenderType, BotID string
	Deadline                               int64
	Scope                                  *[32]byte `json:",omitempty"`
}

// progress 先持久化运行编号再通知界面，人工暂停或换绑时禁止覆盖新状态。
func (b *Bridge) progress(ctx context.Context, turn preparedTurn, e Event, res TurnResponse, waiting bool) error {
	b.mu.Lock()
	cfg := b.cfg.Snapshot()
	if b.closed || ctx.Err() != nil {
		b.mu.Unlock()
		return context.Canceled
	}
	if filter(cfg, e) != Accepted || cfg.Processing != turn.processing || b.cfg.Secrets().AppID != turn.appID {
		b.mu.Unlock()
		return errors.New("消息处理授权已变更")
	}
	topic, err := b.store.GetThread(ctx, e.ThreadID)
	if err != nil || topic.Status == store.StatusPaused || topic.Status == store.StatusDone {
		b.mu.Unlock()
		return errors.New("话题已暂停或不可用")
	}
	deadline, _ := ctx.Deadline()
	state := pendingTurn{MessageID: e.MessageID, SenderID: e.SenderID, SenderType: e.SenderType, BotID: cfg.Feishu.BotOpenID, Deadline: deadline.UnixMilli()}
	// 恢复时要核对原授权，避免旧轮次继承升级后新增的外发权限。
	if turn.processing.Handoff || turn.processing.AutoReplyConfirmed {
		scope := inboxBinding(cfg, turn.appID)
		state.Scope = &scope
	}
	pending, err := json.Marshal(state)
	if err == nil {
		topic.T3ThreadID, topic.T3RunID, topic.T3Binding = res.LocalThreadID, res.RunID, res.Binding
		topic.T3Pending = string(pending)
		topic.Status = store.StatusActive
		if waiting {
			topic.Status = store.StatusT3Waiting
		}
		topic.UpdatedAt = time.Now().UnixMilli()
		err = b.store.UpsertThread(ctx, topic)
	}
	b.mu.Unlock()
	b.emit(e.ThreadID, err)
	return err
}

// RestorePending 在启动监听前恢复未完成的读取，不走入站计数、模型派发或重复消息登记。
func (b *Bridge) RestorePending(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	topics, err := b.store.ListThreads(ctx, store.TopicFilter{})
	if err != nil {
		return err
	}
	cfg := b.cfg.Snapshot()
	for _, topic := range topics {
		if topic.T3Pending == "" || b.workers[topic.FeishuThreadID] != nil {
			continue
		}
		if topic.T3Pending == dispatching {
			// 交接结果未知，保留已接收的消息并提示核查，禁止自动重复提交。
			if err := b.store.MarkDispatchUnknown(ctx, topic.FeishuThreadID, dispatching); err != nil {
				return err
			}
			continue
		}
		var p pendingTurn
		valid := json.Unmarshal([]byte(topic.T3Pending), &p) == nil && topic.T3RunID != "" && topic.T3ThreadID != "" && topic.T3Binding != ""
		if cfg.Processing.Handoff || cfg.Processing.AutoReplyConfirmed {
			valid = valid && p.Scope != nil && *p.Scope == inboxBinding(cfg, b.cfg.Secrets().AppID)
		}
		event := Event{ThreadID: topic.FeishuThreadID, RootMessageID: topic.RootMessageID, ChatID: topic.ChatID, MessageID: p.MessageID, SenderID: p.SenderID, SenderType: p.SenderType, Mentions: []string{p.BotID}}
		// 恢复不延长用户设置的超时。人工终态永远优先。
		if !valid || time.Now().UnixMilli() >= p.Deadline || filter(cfg, event) != Accepted || !cfg.Processing.Enabled || topic.Status != store.StatusActive && topic.Status != store.StatusT3Waiting {
			topic.T3Pending = ""
			if topic.Status == store.StatusT3Waiting || topic.Status == store.StatusActive {
				topic.Status = store.StatusError
			}
			if err := b.store.UpsertThread(ctx, topic); err != nil {
				return err
			}
			continue
		}
		item := queuedEvent{event: event, appID: b.cfg.Secrets().AppID, binding: cfg.Processing, resume: &topic, deadline: p.Deadline}
		// 恢复时先为原固定会话占位，避免其他话题抢先提交。独立执行会话不占用主控。
		if cfg.Processing.Fixed() && topic.T3ThreadID == cfg.Processing.ThreadID {
			select {
			case b.fixed <- struct{}{}:
				item.fixedReserved = true
			default:
			}
		}
		b.enqueue(item)
	}
	return b.restoreInbox(ctx, cfg)
}

// beginHandoff 将主控已结束与执行会话尚未取得编号之间的窗口记为提交中。
// 若此时中断，恢复时要求核对，不能重新消费主控输出而再次创建会话。
func (b *Bridge) beginHandoff(ctx context.Context, turn preparedTurn, e Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cfg := b.cfg.Snapshot()
	if b.closed || ctx.Err() != nil || !turn.processing.Handoff || cfg.Guard.SystemPrompt != turn.guidance || cfg.Processing != turn.processing || filter(cfg, e) != Accepted || b.cfg.Secrets().AppID != turn.appID {
		return errors.New("话题移交已取消或配置已变化")
	}
	t, err := b.store.GetThread(ctx, e.ThreadID)
	if err != nil {
		return err
	}
	if t.Status != store.StatusActive || t.T3ThreadID != turn.processing.ThreadID || t.T3RunID == "" || t.T3Pending == "" {
		return errors.New("话题已变化，停止移交")
	}
	t.T3Pending = dispatching
	t.T3RunID = ""
	return b.store.UpsertThread(ctx, t)
}
