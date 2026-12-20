package main

import (
	"context"
	"sync"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// notices 在用户主动启用时异步发出普通状态通知，避免把远端正文或密钥显示在系统通知中。
type notices struct {
	cfg         *config.Manager
	db          *store.Store
	enabled     bool
	mu          sync.Mutex
	topicStates map[string]string
	pending     map[string]bool
}

// send 仅发送固定状态描述；不影响事件处理时延。
func (n *notices) send(title, body string) {
	n.sendTopic(title, body, "")
}

// sendTopic 按偏好发送可定位到具体话题的通知。
func (n *notices) sendTopic(title, body, id string) {
	if n.enabled && n.cfg.Snapshot().UI.Notifications {
		go func() { _ = desktop.NotifyTopic(title, body, id) }()
	}
}

// newApprovals 仅在出现新的待审批 ID 时通知，重复刷新或过期不打扰用户。
func (n *notices) newApprovals(queue *app.Approvals) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	pending := map[string]bool{}
	fresh := false
	for _, item := range queue.List() {
		pending[item.ID] = true
		fresh = fresh || !n.pending[item.ID]
	}
	n.pending = pending
	return fresh
}

// topic 仅在状态首次进入需要用户处理的阶段时提醒。
func (n *notices) topic(update bridge.Update) {
	if !n.enabled {
		return
	}
	n.mu.Lock()
	topic, err := n.db.GetThread(context.Background(), update.ThreadID)
	if err != nil {
		n.mu.Unlock()
		return
	}
	old := n.topicStates[update.ThreadID]
	switch topic.Status {
	case store.StatusEscalated, store.StatusT3Waiting, store.StatusError:
		n.topicStates[update.ThreadID] = topic.Status
	default:
		delete(n.topicStates, update.ThreadID)
	}
	n.mu.Unlock()
	if old == topic.Status {
		return
	}
	switch topic.Status {
	case store.StatusEscalated:
		n.sendTopic("Kitchen Pass · 待人工拍板", "协作话题达到自动轮次上限，请查看话题记录。", update.ThreadID)
	case store.StatusT3Waiting:
		n.sendTopic("Kitchen Pass · T3 等待确认", "请在 T3 中处理审批或补充信息。", update.ThreadID)
	case store.StatusError:
		n.sendTopic("Kitchen Pass · 处理失败", "请查看话题记录，核实本轮处理结果。", update.ThreadID)
	}
}
