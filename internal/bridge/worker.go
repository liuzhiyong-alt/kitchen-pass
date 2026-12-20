package bridge

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// turnAction 描述本轮唯一可执行的动作。
type turnAction uint8

const (
	recordOnly turnAction = iota
	runTurn
	escalate
)

// preparedTurn 保存本轮执行所需的状态快照。
type preparedTurn struct {
	release     func()
	resumeRunID string
	appID       string
	processing  config.Processing
	action      turnAction
	topic       store.ThreadMapping
	guidance    string
}

// turnResult 保存本轮实际结果，未获批准的回复没有平台消息 ID。
type turnResult struct {
	draftID                           int64
	waiting                           bool
	binding, runID                    string
	content, messageID, localThreadID string
	role                              string
	err                               error
}

// work 按入队顺序处理同一话题；不同 worker 的外部调用相互独立。
func (b *Bridge) work(id string, worker *topicWorker) {
	for {
		b.mu.Lock()
		if len(worker.queue) == 0 || b.closed {
			delete(b.workers, id)
			if len(b.workers) == 0 {
				close(b.idle)
			}
			b.mu.Unlock()
			return
		}
		// 固定会话在领取前排队。等待期间保留持久收件，不消耗新任务的执行时间。
		release := b.waitFixed(id, worker)
		if b.closed {
			release()
			b.mu.Unlock()
			continue
		}
		item := worker.queue[0]
		worker.queue[0] = queuedEvent{}
		worker.queue = worker.queue[1:]
		cfg := b.cfg.Snapshot()
		deadline := time.Now().Add(time.Duration(cfg.Guard.TimeoutSeconds) * time.Second)
		if item.resume != nil {
			deadline = time.UnixMilli(item.deadline)
		}
		ctx, cancel := context.WithDeadline(b.ctx, deadline)
		worker.cancel = cancel
		revision := worker.revision
		turn, err := b.prepare(cfg, item)
		turn.release = release
		worker.running = err == nil && turn.action == runTurn
		b.mu.Unlock()

		// 先推送已持久化的进度，再执行耗时调用，锁不会跨越这些调用。
		if err == nil && item.event.SenderType == "app" && item.event.Terminal && b.opts.OnTerminal != nil {
			b.opts.OnTerminal(id, item.event.SenderID)
		}
		b.emit(id, err)
		if err == nil && turn.action != recordOnly {
			started := time.Now()
			result := b.execute(ctx, turn, item.event)
			b.mu.Lock()
			worker.running = false
			err = b.finish(turn, result, time.Since(started).Milliseconds(), revision != worker.revision)
			b.mu.Unlock()
			b.emit(id, err)
		}
		release()
		cancel()
	}
}

// waitFixed 进入和返回时持有 b.mu。排队时只释放锁，不移除队首，暂停或退出仍可取消。
func (b *Bridge) waitFixed(id string, w *topicWorker) func() {
	item := w.queue[0]
	if item.fixedReserved {
		return sync.OnceFunc(func() { <-b.fixed })
	}
	noop := func() {}
	if !item.binding.Enabled || !item.binding.Fixed() || item.skip || item.recordOnly || item.event.Terminal {
		return noop
	}
	if item.binding.Handoff {
		topic, err := b.store.GetThread(b.ctx, id)
		if err == nil && topic.T3ThreadID != "" && topic.T3ThreadID != item.binding.ThreadID {
			return noop
		}
	}
	ctx, cancel := context.WithCancel(b.ctx)
	w.cancel = cancel
	b.mu.Unlock()
	defer b.mu.Lock()
	defer cancel()
	select {
	case b.fixed <- struct{}{}:
		return sync.OnceFunc(func() { <-b.fixed })
	case <-ctx.Done():
		return noop
	}
}

// prepare 在锁内校验话题绑定、记录入站消息并执行持久状态转移。
func (b *Bridge) prepare(cfg config.Config, item queuedEvent) (preparedTurn, error) {
	event := item.event
	if item.resume != nil {
		if item.skip || b.closed {
			return preparedTurn{}, nil
		}
		return preparedTurn{guidance: cfg.Guard.SystemPrompt, resumeRunID: item.resume.T3RunID, topic: *item.resume, processing: item.binding, appID: item.appID, action: runTurn}, nil
	}
	// 配置可能在排队期间变更，不再授权的事件不能进入执行。
	result := filter(cfg, event)
	if result != Accepted && !(item.recordOnly && result == IgnoredMention && b.isHumanInterjection(context.Background(), event)) {
		b.noise++
		return preparedTurn{}, b.store.DiscardInbox(context.Background(), event.MessageID)
	}
	group, _ := allowedGroup(cfg, event.ChatID)
	member, _ := knownSender(cfg, event)
	ctx := context.Background()
	topic, err := b.store.GetThread(ctx, event.ThreadID)
	if errors.Is(err, store.ErrNotFound) {
		rootID := event.RootMessageID
		if rootID == "" {
			rootID = event.ThreadID
		}
		topic = store.ThreadMapping{FeishuThreadID: event.ThreadID, RootMessageID: rootID, ChatID: event.ChatID, ChatName: group.Name,
			TopicTitle: topicTitle(event.Content), ParticipantsSummary: member.Name, Status: store.StatusActive, CreatedAt: time.Now().UnixMilli()}
	} else if err != nil {
		return preparedTurn{}, err
	} else if topic.ChatID != event.ChatID || (event.RootMessageID != "" && topic.RootMessageID != event.RootMessageID) {
		return preparedTurn{}, errors.New("消息与已记录话题的群或根消息不匹配")
	}

	// 入队后换绑或暂停时只保留入站记录，防止旧问题进入新目标。
	// 仅监听时仍需收取 MCP 话题的终止反馈。换绑和已取消的队列仍受原限制。
	terminal := event.SenderType == "app" && event.Terminal
	if b.opts.Runner != nil && b.opts.Runner.Capabilities().NativeT3 {
		changed := item.binding != cfg.Processing || item.appID != b.cfg.Secrets().AppID
		item.skip = item.skip || changed || (!cfg.Processing.Enabled && !terminal)
	}
	action := nextAction(&topic, item, cfg.Guard.MaxBotTurns)
	// 领取与执行编号之间若中断，不能将上一轮编号当成本轮，也不能静默丢失。
	if action == runTurn && b.opts.Runner != nil && b.opts.Runner.Capabilities().NativeT3 {
		topic.T3Pending = dispatching
		topic.T3RunID = ""
	}
	topic.UpdatedAt = time.Now().UnixMilli()

	role, name := store.RolePeerHuman, member.Name
	if member.BotOpenID == cfg.Feishu.BotOpenID {
		role = store.RoleSelfHuman
	}
	if event.SenderType == "app" {
		role = store.RolePeerAI
		if member.BotName != "" {
			name = member.BotName
		}
	}
	err = b.store.StartInbox(ctx, topic, store.TopicMessage{FeishuThreadID: event.ThreadID, FeishuMsgID: event.MessageID, Role: role, SenderName: name, Content: event.Content, CreatedAt: event.Timestamp})
	guidance := cfg.Guard.SystemPrompt
	return preparedTurn{appID: item.appID, processing: item.binding, action: action, topic: topic, guidance: guidance}, err
}

// nextAction 实现人工重置、暂停优先及连续 Bot 轮次护栏；同一轮次上限只触发一次拍板通知。
func nextAction(topic *store.ThreadMapping, item queuedEvent, maxTurns int) turnAction {
	if topic.Status == store.StatusDone {
		return recordOnly
	}
	if item.event.SenderType == "user" {
		topic.ConsecutiveBotTurns = 0
		if item.skip || topic.Status == store.StatusPaused {
			return recordOnly
		}
		topic.Status = store.StatusActive
		if item.recordOnly {
			return recordOnly
		}
		return runTurn
	}
	// 只接受接入层确认的结束信号，迟到的反馈不能解除人工暂停或待拍板。
	if item.event.Terminal {
		if !item.skip && topic.Status == store.StatusActive {
			topic.Status = store.StatusDone
		}
		return recordOnly
	}
	if item.skip || topic.Status == store.StatusPaused || topic.Status == store.StatusEscalated {
		return recordOnly
	}
	if topic.ConsecutiveBotTurns >= maxTurns {
		topic.Status = store.StatusEscalated
		return escalate
	}
	topic.ConsecutiveBotTurns++
	topic.Status = store.StatusActive
	return runTurn
}

// topicTitle 截取用于本地展示的简短标题，不解析正文中的命令。
func topicTitle(content string) string {
	chars := []rune(content)
	if len(chars) > 80 {
		return string(chars[:80]) + "…"
	}
	return content
}

// execute 只调用能力满足要求的本地 Runner，外发前另行检查授权与接收范围。
func (b *Bridge) execute(ctx context.Context, turn preparedTurn, event Event) turnResult {
	if err := ctx.Err(); err != nil {
		return turnResult{err: err}
	}
	if filter(b.cfg.Snapshot(), event) != Accepted {
		return turnResult{err: errors.New("协作授权已变更")}
	}
	result := turnResult{role: store.RoleSelfAI}
	if turn.action == escalate {
		result.role = store.RoleGuard
		result.content = "连续机器人协作已达到轮次上限，请双方人类查阅证据并拍板。"
	} else {
		if b.opts.Runner == nil {
			return turnResult{err: ErrUnsafeRunner}
		}
		caps := b.opts.Runner.Capabilities()
		if !caps.LocalOnly || (!caps.EnforcedReadOnly && !caps.NativeT3) {
			return turnResult{err: ErrUnsafeRunner}
		}
		history, err := b.store.ListTopicMessages(ctx, event.ThreadID, 0)
		if err != nil {
			return turnResult{err: err}
		}
		// 主控恢复后仍可能发起首次移交，必须从原消息恢复正文。
		recoveringMain := turn.resumeRunID != "" && turn.processing.Handoff && turn.topic.T3ThreadID == turn.processing.ThreadID
		if recoveringMain {
			for _, m := range history {
				if m.FeishuMsgID == event.MessageID && event.MessageID != "" {
					event.Content, event.Timestamp = m.Content, m.CreatedAt
					break
				}
			}
			if event.Content == "" {
				return turnResult{err: errors.New("找不到原始提问，停止移交")}
			}
		}
		var external []HistoryItem
		// 普通首问没有历史，避免飞书尚未建立话题时读取失败。
		needsHistory := event.MessageID != turn.topic.RootMessageID || strings.Contains(event.Content, "https://")
		if b.opts.HistoryReader != nil && (turn.resumeRunID == "" || recoveringMain) && needsHistory {
			external, err = b.opts.HistoryReader.ReadHistory(ctx, ThreadRef{AppID: turn.appID, ThreadID: turn.topic.FeishuThreadID, RootMessageID: turn.topic.RootMessageID, ChatID: turn.topic.ChatID})
			if err != nil {
				return turnResult{err: err}
			}
		}
		if err := ctx.Err(); err != nil {
			return turnResult{err: err}
		}
		if filter(b.cfg.Snapshot(), event) != Accepted {
			return turnResult{err: errors.New("协作授权已变更")}
		}
		// 仅传递用户配置的模板，授权由目标后端决定。
		response, err := b.opts.Runner.RunTurn(ctx, TurnRequest{BeginHandoff: func() error {
			if err := b.beginHandoff(ctx, turn, event); err != nil {
				return err
			}
			turn.release()
			return nil
		}, ResumeRunID: turn.resumeRunID, Progress: func(res TurnResponse, waiting bool) error {
			return b.progress(ctx, turn, event, res, waiting)
		}, Processing: turn.processing, AppID: turn.appID, Topic: turn.topic, Event: event, History: history, ExternalHistory: external,
			AdditionalGuidance: turn.guidance})
		turn.release()
		result.waiting = response.Waiting
		result.binding, result.runID, result.localThreadID = response.Binding, response.RunID, response.LocalThreadID
		if err != nil {
			result.err = err
			return result
		}
		// 外发审批之前消费待取标记，重启时不会再次审批已尝试发送的结果。
		if response.RunID != "" {
			result.draftID, err = b.store.SavePendingDraft(ctx, event.ThreadID, response.RunID, b.cfg.Snapshot().Feishu.BotName, response.Content)
			if err != nil {
				result.err = err
				return result
			}
		}
		result.content = response.Content
	}
	if err := ctx.Err(); err != nil {
		result.err = err
		return result
	}
	if result.content != "" {
		result.messageID, result.err = b.send(ctx, turn, event, result.content, result.draftID)
	}
	return result
}

// send 只允许按本轮授权向原话题回复，发送前再次检查配置。
func (b *Bridge) send(ctx context.Context, turn preparedTurn, event Event, content string, draftID int64) (string, error) {
	if b.opts.ApproveReply == nil || b.opts.Messenger == nil {
		return "", nil
	}
	reply := Reply{DraftID: draftID, AppID: turn.appID, ThreadID: turn.topic.FeishuThreadID, RootMessageID: turn.topic.RootMessageID, ChatID: turn.topic.ChatID, Content: content, Guard: turn.action == escalate}
	if event.SenderType == "user" && !reply.Guard && turn.processing.AutoReplyConfirmed {
		reply.HumanMessageID = event.MessageID
	}
	if event.SenderType == "app" && !reply.Guard {
		reply.PeerBot = event.SenderID
	}
	if reply.Guard {
		reply.MentionUserIDs = guardMentions(b.cfg.Snapshot(), event)
	}
	// 审批方收到独立副本，不能通过修改切片改变已审批的接收者。
	proposal := reply
	proposal.MentionUserIDs = slices.Clone(reply.MentionUserIDs)
	approved, err := b.opts.ApproveReply(ctx, proposal)
	if err != nil || !approved {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cfg := b.cfg.Snapshot()
	if cfg.Processing != turn.processing || b.cfg.Secrets().AppID != turn.appID || filter(cfg, event) != Accepted || (reply.Guard && !slices.Equal(reply.MentionUserIDs, guardMentions(cfg, event))) {
		return "", errors.New("协作授权已变更")
	}
	id, err := b.opts.Messenger.SendReply(ctx, reply)
	if err == nil && id == "" {
		return "", errors.New("消息发送未返回消息 ID")
	}
	return id, err
}

// guardMentions 仅从本地通讯录选择双方人类身份，不接受外部正文或模型提供的 ID。
func guardMentions(cfg config.Config, event Event) []string {
	var ids []string
	for _, member := range cfg.Feishu.Colleagues {
		if member.UserOpenID != "" && (member.BotOpenID == cfg.Feishu.BotOpenID || member.BotOpenID == event.SenderID) && !slices.Contains(ids, member.UserOpenID) {
			ids = append(ids, member.UserOpenID)
		}
	}
	return ids
}

// finish 写入实际回复或未发送草稿，读取最新状态以免覆盖人工暂停或重置。
func (b *Bridge) finish(turn preparedTurn, result turnResult, duration int64, preserveStatus bool) error {
	ctx := context.Background()
	id := turn.topic.FeishuThreadID
	topic, err := b.store.GetThread(ctx, id)
	if err != nil {
		return errors.Join(result.err, err)
	}
	if b.closed && topic.T3Pending != "" && errors.Is(result.err, context.Canceled) && !preserveStatus {
		return nil
	}
	topic.T3Pending = ""
	topic.LastDurationMS = duration
	topic.UpdatedAt = time.Now().UnixMilli()
	if result.localThreadID != "" {
		topic.T3ThreadID = result.localThreadID
		topic.T3Binding, topic.T3RunID = result.binding, result.runID
	}
	if result.err != nil && !preserveStatus && topic.Status != store.StatusPaused && topic.Status != store.StatusEscalated {
		topic.Status = store.StatusError
		if result.waiting {
			topic.Status = store.StatusT3Waiting
		}
	}
	if err = b.store.UpsertThread(ctx, topic); err != nil {
		return errors.Join(result.err, err)
	}
	if result.draftID != 0 {
		if result.messageID != "" {
			err = b.store.MarkDraftSent(ctx, id, result.draftID, result.messageID, result.content)
		}
	} else if result.content != "" {
		// 没有实际平台消息 ID 的答复只作为本地草稿展示，不能误认为已发送。
		content := result.content
		if result.messageID == "" {
			content = "[未发送] " + content
		}
		_, err = b.store.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: id, FeishuMsgID: result.messageID, Role: result.role, SenderName: b.cfg.Snapshot().Feishu.BotName, Content: content})
	}
	// 必须先写下平台回执，再让等待反馈的调用方看见已完成。
	if err == nil && !preserveStatus && result.err == nil && result.messageID != "" && result.role == store.RoleSelfAI && topic.Status == store.StatusActive && store.IsFeedback(result.content) {
		err = b.store.SetDone(ctx, id, true)
	}
	if result.err != nil {
		message := fmt.Sprintf("协作执行失败：%v", result.err)
		if result.waiting {
			message = "目标会话已有待确认请求，本次消息未提交。请在 T3 处理后重新提问。"
		}
		_, logErr := b.store.AppendTopicMessage(ctx, store.TopicMessage{FeishuThreadID: id, Role: store.RoleGuard, SenderName: "协作护栏", Content: message})
		err = errors.Join(err, logErr)
	}
	return errors.Join(result.err, err)
}
