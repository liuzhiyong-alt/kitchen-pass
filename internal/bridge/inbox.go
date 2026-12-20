package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/json"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// inboxEntry 只保存执行所需的事件和绑定摘要，不复制应用密钥、会话令牌或提示词。
type inboxEntry struct {
	Event            Event
	Binding          [32]byte
	Skip, RecordOnly bool
}

// inboxBinding 阻止旧任务被自动投递给更换后的应用、执行目标或提示词。
func inboxBinding(cfg config.Config, app string) [32]byte {
	data, _ := json.Marshal([]any{app, cfg.Feishu.BotOpenID, cfg.Processing, cfg.Guard.SystemPrompt, cfg.Runner})
	return sha256.Sum256(data)
}

// encodeInbox 将接收时的权限快照与去重标识写入同一行。
func encodeInbox(cfg config.Config, item queuedEvent) (string, error) {
	raw, err := json.Marshal(inboxEntry{item.event, inboxBinding(cfg, item.appID), item.skip, item.recordOnly})
	return string(raw), err
}

// restoreInbox 在原执行轮次之后追加未开始的任务，同话题按接收顺序执行。
func (b *Bridge) restoreInbox(ctx context.Context, cfg config.Config) error {
	rows, err := b.store.ListInbox(ctx)
	if err != nil {
		return err
	}
	app := b.cfg.Secrets().AppID
	binding := inboxBinding(cfg, app)
	queued := map[string]bool{}
	for _, worker := range b.workers {
		for _, q := range worker.queue {
			queued[q.event.MessageID] = true
		}
	}
	for _, row := range rows {
		if queued[row.MessageID] {
			continue
		}
		var p inboxEntry
		if json.Unmarshal([]byte(row.Pending), &p) != nil || p.Event.MessageID != row.MessageID || p.Event.ThreadID != row.FeishuThreadID || p.Binding != binding {
			if err := b.store.DiscardInbox(ctx, row.MessageID); err != nil {
				return err
			}
			continue
		}
		// prepare 还会校验当前白名单、暂停状态和群归属。
		b.enqueue(queuedEvent{event: p.Event, binding: cfg.Processing, appID: app, skip: p.Skip, recordOnly: p.RecordOnly})
	}
	return nil
}
