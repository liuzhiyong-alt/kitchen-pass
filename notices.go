package main

import (
	"context"
	"sync"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// notices 在用户主动启用时异步发出普通状态通知，避免把远端正文或密钥显示在系统通知中。
type notices struct {
	cfg       *config.Manager
	db        *store.Store
	enabled   bool
	mu        sync.Mutex
	escalated map[string]bool
}

// send 仅发送固定状态描述；不影响事件处理时延。
func (n *notices) send(title, body string) {
	if n.enabled && n.cfg.Snapshot().UI.Notifications {
		go func() { _ = desktop.Notify(title, body) }()
	}
}

// topic 在进入待拍板状态时只通知一次；人工重置后允许下一次提醒。
func (n *notices) topic(update bridge.Update) {
	if !n.enabled {
		return
	}
	topic, err := n.db.GetThread(context.Background(), update.ThreadID)
	if err != nil {
		return
	}
	n.mu.Lock()
	was := n.escalated[update.ThreadID]
	if topic.Status == store.StatusEscalated {
		n.escalated[update.ThreadID] = true
	} else {
		delete(n.escalated, update.ThreadID)
	}
	n.mu.Unlock()
	if topic.Status == store.StatusEscalated && !was {
		n.send("Kitchen Pass · 待人工拍板", "协作话题达到自动轮次上限，请查看话题记录。")
	}
}
