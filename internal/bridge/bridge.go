package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Bridge 负责事件准入、每话题 FIFO 队列及话题控制。mu 只保护短暂的持久状态读写和队列；外部调用不持锁。
type Bridge struct {
	cfg    *config.Manager
	store  *store.Store
	opts   Options
	ctx    context.Context
	cancel context.CancelFunc

	mu      sync.Mutex
	workers map[string]*topicWorker
	fixed   chan struct{}
	idle    chan struct{}
	closed  bool
	noise   uint64
}

// queuedEvent 保存已验证的事件及暂停时标记的不可执行状态。
type queuedEvent struct {
	fixedReserved bool
	resume        *store.ThreadMapping
	deadline      int64
	appID         string
	binding       config.Processing
	event         Event
	skip          bool
	recordOnly    bool
}

// topicWorker 仅在含有待执行或正在执行的事件时存在。
type topicWorker struct {
	running  bool
	queue    []queuedEvent
	cancel   context.CancelFunc
	revision uint64 // 本地暂停或重置的版本，避免旧执行结果覆盖人工控制。
}

// New 创建引擎。缺少执行能力或审批时仍可记录事件，但不会执行不安全的后端或外发。
func New(cfg *config.Manager, db *store.Store, opts Options) *Bridge {
	ctx, cancel := context.WithCancel(context.Background())
	idle := make(chan struct{})
	close(idle)
	return &Bridge{fixed: make(chan struct{}, 1), cfg: cfg, store: db, opts: opts, ctx: ctx, cancel: cancel, workers: make(map[string]*topicWorker), idle: idle}
}

// Handle 完成准入和原子去重后立即入队，不等待执行、审批或消息发送。
func (b *Bridge) Handle(ctx context.Context, event Event) (Disposition, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cfg := b.cfg.Snapshot()
	result := filter(cfg, event)
	// 普通群首问只有根消息 ID，首次回复后才收到话题 ID。沿用已有键，保留暂停状态和队列。
	if (result == Accepted || result == IgnoredMention) && event.RootMessageID != "" && event.ThreadID != event.RootMessageID {
		root, err := b.store.GetThread(ctx, event.RootMessageID)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return "", err
		}
		if b.workers[event.RootMessageID] != nil || (err == nil && root.RootMessageID == event.RootMessageID) {
			event.ThreadID = event.RootMessageID
		}
	}
	recordOnly := result == IgnoredMention && b.isHumanInterjection(ctx, event)
	if result != Accepted && !recordOnly {
		b.noise++
		return result, nil
	}
	// 根消息没有独立 thread ID 时用根消息 ID 归一化话题。
	if event.ThreadID == "" {
		event.ThreadID = event.RootMessageID
		if event.ThreadID == "" {
			event.ThreadID = event.MessageID
		}
	}
	// 查询现有话题状态，避免暂停期间接收的消息在快速恢复后被误执行。
	topic, err := b.store.GetThread(ctx, event.ThreadID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return "", err
	}
	if err == nil && (topic.ChatID != event.ChatID || (event.RootMessageID != "" && topic.RootMessageID != event.RootMessageID)) {
		b.noise++
		return IgnoredInvalid, nil
	}
	paused := topic.Status == store.StatusPaused || topic.Status == store.StatusDone
	item := queuedEvent{event: event, binding: cfg.Processing, appID: b.cfg.Secrets().AppID, skip: paused, recordOnly: recordOnly}
	payload, err := encodeInbox(cfg, item)
	if err != nil {
		return "", err
	}
	fresh, err := b.store.MarkProcessed(ctx, store.ProcessedMessage{Pending: payload, MessageID: event.MessageID, FeishuThreadID: event.ThreadID, SenderID: event.SenderID, SenderType: event.SenderType})
	if err != nil {
		return "", err
	}
	if !fresh {
		b.noise++
		return IgnoredDuplicate, nil
	}
	// 复制可变的输入，避免接入层复用事件缓冲区影响后台执行。
	event.Mentions = slices.Clone(event.Mentions)
	item.event = event
	b.enqueue(item)
	return Accepted, nil
}

// enqueue 在引擎锁内复用每话题队列，恢复的旧轮早于新入站消息。
func (b *Bridge) enqueue(item queuedEvent) {
	event := item.event
	worker := b.workers[event.ThreadID]
	if worker == nil {
		if len(b.workers) == 0 {
			b.idle = make(chan struct{})
		}
		worker = &topicWorker{}
		b.workers[event.ThreadID] = worker
		go b.work(event.ThreadID, worker)
	}
	worker.queue = append(worker.queue, item)
}

// isHumanInterjection 允许已知人类在已有白名单话题中插话重置轮次，但不触发 Agent。
func (b *Bridge) isHumanInterjection(ctx context.Context, event Event) bool {
	if event.SenderType != "user" || event.MessageID == "" || event.ThreadID == "" {
		return false
	}
	cfg := b.cfg.Snapshot()
	if _, ok := knownSender(cfg, event); !ok {
		return false
	}
	topic, err := b.store.GetThread(ctx, event.ThreadID)
	return err == nil && topic.ChatID == event.ChatID && (event.RootMessageID == "" || event.RootMessageID == topic.RootMessageID)
}

// filter 只依据结构化的身份与群配置，不将正文当作控制信息。
func filter(cfg config.Config, event Event) Disposition {
	if cfg.Mode != config.ModeFull || !cfg.Listening {
		return IgnoredMode
	}
	if _, ok := allowedGroup(cfg, event.ChatID); !ok {
		return IgnoredGroup
	}
	if cfg.Feishu.BotOpenID == "" || event.SenderID == cfg.Feishu.BotOpenID {
		return IgnoredSelf
	}
	if !slices.Contains(event.Mentions, cfg.Feishu.BotOpenID) || slices.Contains(event.Mentions, "all") || slices.Contains(event.Mentions, "@all") {
		return IgnoredMention
	}
	if event.MessageID == "" || event.SenderID == "" {
		return IgnoredInvalid
	}
	if _, ok := knownSender(cfg, event); !ok {
		return IgnoredIdentity
	}
	return Accepted
}

// allowedGroup 返回启用的协作群信息。
func allowedGroup(cfg config.Config, id string) (config.GroupEntry, bool) {
	for _, group := range cfg.Feishu.AllowedGroups {
		if group.Enabled && group.ID == id {
			return group, true
		}
	}
	return config.GroupEntry{}, false
}

// knownSender 以类型及精确 OpenID 组合匹配已知团队成员，名称和别名不参与鉴权。
func knownSender(cfg config.Config, event Event) (config.Colleague, bool) {
	for _, colleague := range cfg.Feishu.Colleagues {
		if (event.SenderType == "user" && colleague.UserOpenID != "" && colleague.UserOpenID == event.SenderID) ||
			(event.SenderType == "app" && colleague.BotOpenID != "" && colleague.BotOpenID == event.SenderID) {
			return colleague, true
		}
	}
	return config.Colleague{}, false
}

// NoiseCount 返回本次进程启动以来准入拒绝的事件数，包括重复消息。
func (b *Bridge) NoiseCount() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.noise
}

// ActiveCount 返回包含待执行或正在执行事件的实际话题数。
func (b *Bridge) ActiveCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.workers)
}

// WaitIdle 等待当前已接收的所有话题队列执行完毕。
func (b *Bridge) WaitIdle(ctx context.Context) error {
	b.mu.Lock()
	idle := b.idle
	b.mu.Unlock()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close 停止接收事件，取消执行并等待 worker 退出。调用者应在 Close 返回后关闭 Store。
func (b *Bridge) Close(ctx context.Context) error {
	b.mu.Lock()
	b.closed = true
	b.cancel()
	for id := range b.workers {
		b.cancelTopicLocked(id)
	}
	b.mu.Unlock()
	return b.WaitIdle(ctx)
}

// SetPaused 持久化话题暂停开关；暂停时取消执行并禁止已排队的消息启动新执行。
func (b *Bridge) SetPaused(ctx context.Context, id string, paused bool) error {
	return b.control(ctx, id, paused, b.store.SetPaused)
}

// SetDone 人工收敛时取消当前和排队中的任务，直到明确重开。
func (b *Bridge) SetDone(ctx context.Context, id string, done bool) error {
	return b.control(ctx, id, done, b.store.SetDone)
}

// control 在同一锁下同步持久化状态和在途任务。
func (b *Bridge) control(ctx context.Context, id string, paused bool, set func(context.Context, string, bool) error) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	err := set(ctx, id, paused)
	if err == nil {
		if worker := b.workers[id]; worker != nil {
			worker.revision++
		}
		if paused {
			b.cancelTopicLocked(id)
		}
	}
	b.mu.Unlock()
	if err == nil {
		b.emit(id, nil)
	}
	return err
}

// ResetTurns 仅供可信本地控制层调用，重置轮次并恢复 active 状态。
func (b *Bridge) ResetTurns(ctx context.Context, id string) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	err := b.store.ResetTurns(ctx, id)
	if err == nil {
		if worker := b.workers[id]; worker != nil {
			worker.revision++
		}
	}
	b.mu.Unlock()
	if err == nil {
		b.emit(id, nil)
	}
	return err
}

// CancelTopic 取消正在执行及已排队的任务，不修改持久暂停开关。
func (b *Bridge) CancelTopic(id string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cancelTopicLocked(id)
}

// cancelTopicLocked 标记排队消息仍可审计但不可执行，取消当前上下文。调用方必须持锁。
func (b *Bridge) cancelTopicLocked(id string) bool {
	worker := b.workers[id]
	if worker == nil {
		return false
	}
	if !b.closed {
		// 显式取消不能在下次启动时重新执行。正常退出则保留未开始的队列。
		if err := b.store.SkipInbox(context.Background(), id); err != nil {
			return false
		}
	}
	for i := range worker.queue {
		worker.queue[i].skip = true
	}
	if worker.cancel != nil {
		worker.cancel()
	}
	return true
}

// emit 发送轻量状态刷新通知，不在引擎锁内调用外部代码。
func (b *Bridge) emit(id string, err error) {
	if b.opts.OnUpdate == nil {
		return
	}
	update := Update{Type: "topic.updated", ThreadID: id}
	if err != nil {
		update.Error = fmt.Sprint(err)
	}
	b.opts.OnUpdate(update)
}

// Running 返回正在处理的真实话题，排队和仅入库的消息不会被算成运行中。
func (b *Bridge) Running() map[string]bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	ids := map[string]bool{}
	for id, w := range b.workers {
		if w.running {
			ids[id] = true
		}
	}
	return ids
}
