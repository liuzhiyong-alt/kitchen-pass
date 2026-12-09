package app

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"
)

// Approval 显示一次待用户明确批准的实际目标和完整发送正文。
type Approval struct {
	ID      string `json:"id"`
	Target  string `json:"target"`
	Content string `json:"content"`
}

type pendingApproval struct {
	Approval
	decision chan bool
}

// Approvals 在内存中保留短时发送确认；不持久化正文或授权。
type Approvals struct {
	mu      sync.Mutex
	pending map[string]pendingApproval
	notify  func()
}

// NewApprovals 创建待审批队列。
func NewApprovals(notify func()) *Approvals {
	return &Approvals{pending: map[string]pendingApproval{}, notify: notify}
}

// Await 等待本地用户批准实际发送内容；超时、取消及拒绝均禁止发送。
func (a *Approvals) Await(ctx context.Context, target, content string) error {
	id := rand.Text()
	p := pendingApproval{Approval: Approval{ID: id, Target: target, Content: content}, decision: make(chan bool, 1)}
	a.mu.Lock()
	if len(a.pending) >= 8 {
		a.mu.Unlock()
		return errors.New("待确认请求过多")
	}
	a.pending[id] = p
	a.mu.Unlock()
	a.changed()
	defer func() { a.mu.Lock(); delete(a.pending, id); a.mu.Unlock(); a.changed() }()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case accepted := <-p.decision:
		if !accepted {
			return errors.New("用户拒绝发送")
		}
		return ctx.Err()
	}
}

// List 返回不包含秘密的待确认草稿。
func (a *Approvals) List() []Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Approval, 0, len(a.pending))
	for _, p := range a.pending {
		out = append(out, p.Approval)
	}
	return out
}

// Get 返回指定待确认草稿的独立快照。
func (a *Approvals) Get(id string) (Approval, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pending[id]
	return p.Approval, ok
}

// Decide 消费唯一待确认请求；重复批准不能重复发送。
func (a *Approvals) Decide(id string, allow bool) error {
	a.mu.Lock()
	p, ok := a.pending[id]
	if ok {
		delete(a.pending, id)
		p.decision <- allow
	}
	a.mu.Unlock()
	if !ok {
		return errors.New("请求已结束")
	}
	a.changed()
	return nil
}

// changed 通知 UI 重新读取待确认列表。
func (a *Approvals) changed() {
	if a.notify != nil {
		a.notify()
	}
}
