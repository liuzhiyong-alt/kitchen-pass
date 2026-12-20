package app

import (
	"context"
	"crypto/rand"
	"errors"
	"sort"
	"sync"
	"time"
)

// Approval 显示一次待用户明确批准的实际目标和完整发送正文。
type Approval struct {
	ThreadID       string `json:"thread_id,omitempty"`
	DiscussionPeer string `json:"discussion_peer,omitempty"`
	scope          discussionScope
	limit          int
	ExpiresMS      int64  `json:"expires_ms"`
	ExpiresAt      int64  `json:"expires_at"`
	Title          string `json:"title,omitempty"`
	Mentions       string `json:"mentions,omitempty"`
	ID             string `json:"id"`
	Target         string `json:"target"`
	Content        string `json:"content"`
}

type pendingApproval struct {
	Approval
	decision chan bool
	deadline time.Time
	started  time.Time
}

// Approvals 在内存中保留短时发送确认；不持久化正文或授权。
type Approvals struct {
	discussions   map[string]Discussion
	draining      bool
	activeRetries int
	retries       sync.WaitGroup
	results       []ApprovalResult
	mu            sync.Mutex
	pending       map[string]pendingApproval
	notify        func()
}

// NewApprovals 创建待审批队列。
func NewApprovals(notify func()) *Approvals {
	return &Approvals{pending: map[string]pendingApproval{}, notify: notify}
}

// Await 等待本地用户批准实际发送内容；超时、取消及拒绝均禁止发送。
func (a *Approvals) Await(ctx context.Context, target, content string) error {
	return a.await(ctx, Approval{ID: rand.Text(), Target: target, Content: content}, nil)
}

// await 让界面倒计时与真实请求共用较早的截止时间。
func (a *Approvals) await(ctx context.Context, draft Approval, retry func(context.Context) error) error {
	id := draft.ID
	// 入站回复沿用任务剩余时限，避免在用户仍有处理时间时提前失效。MCP 保留独立时限。
	timeout := 90 * time.Second
	if draft.scope.Peer != "" || retry != nil {
		timeout = 5 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	draft.ExpiresAt = deadline.Unix()
	draft.ExpiresMS = deadline.UnixMilli()
	p := pendingApproval{Approval: draft, decision: make(chan bool, 1), deadline: deadline, started: time.Now()}
	a.mu.Lock()
	if len(a.pending) >= 8 {
		a.mu.Unlock()
		return errors.New("待确认请求过多")
	}
	a.pending[id] = p
	a.mu.Unlock()
	a.changed()

	var accepted bool
	select {
	case <-ctx.Done():
	case accepted = <-p.decision:
	}
	// 以真实截止时间为准。已完成决策的请求即使遇到取消也不能重新使用。
	a.mu.Lock()
	_, undecided := a.pending[id]
	delete(a.pending, id)
	a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		if errors.Is(err, context.DeadlineExceeded) && undecided {
			a.record(id, "expired", retry)
		} else {
			a.record(id, "cancelled", nil)
		}
		return err
	}
	if !accepted {
		a.record(id, "rejected", nil)
		return errors.New("用户拒绝发送")
	}
	a.record(id, "approved", nil)
	return nil
}

// List 返回不包含秘密的待确认草稿。
func (a *Approvals) List() []Approval {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]Approval, 0, len(a.pending))
	for _, p := range a.pending {
		out = append(out, p.Approval)
	}
	sort.Slice(out, func(i, j int) bool { return a.pending[out[i].ID].started.Before(a.pending[out[j].ID].started) })
	return out
}

// Get 返回指定待确认草稿的独立快照。
func (a *Approvals) Get(id string) (Approval, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	p, ok := a.pending[id]
	return p.Approval, ok && time.Now().Before(p.deadline)
}

// Decide 消费唯一待确认请求；重复批准不能重复发送。
func (a *Approvals) Decide(id string, allow bool) error {
	a.mu.Lock()
	p, ok := a.pending[id]
	ok = ok && time.Now().Before(p.deadline)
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
