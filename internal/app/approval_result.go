package app

import (
	"context"
	"errors"
	"slices"
	"time"
)

// ApprovalResult 返回审批编号、状态与重审标志。重审闭包仅在本机内存中短时有效。
type ApprovalResult struct {
	ID           string `json:"id"`
	Status       string `json:"status"`
	Retryable    bool   `json:"retryable"`
	RetryUntilMS int64  `json:"retry_until_ms,omitempty"`
	retry        func(context.Context) error
	until        time.Time
}

// record 更新已离开待审批队列的请求，保留最近八项，状态不包含消息正文。
func (a *Approvals) record(id, status string, retry func(context.Context) error) {
	if a == nil || id == "" {
		return
	}
	a.mu.Lock()
	a.results = slices.DeleteFunc(a.results, func(v ApprovalResult) bool { return v.ID == id })
	a.results = append(a.results, ApprovalResult{ID: id, Status: status, until: time.Now().Add(5 * time.Minute), retry: retry})
	if len(a.results) > 8 {
		a.results = slices.Delete(a.results, 0, 1)
	}
	a.mu.Unlock()
	a.changed()
}

// Results 返回最近的处理结果。只在本地保留重审所需的内部引用。
func (a *Approvals) Results() []ApprovalResult {
	a.mu.Lock()
	defer a.mu.Unlock()
	result := make([]ApprovalResult, 0, len(a.results))
	for i := len(a.results) - 1; i >= 0; i-- {
		v := &a.results[i]
		if time.Now().After(v.until) {
			v.retry = nil
			continue
		}
		item := ApprovalResult{ID: v.ID, Status: v.Status, Retryable: v.retry != nil}
		// 只为尚未尝试发送的可重审草稿提供真实截止时间，刷新页面不延长有效期。
		if item.Retryable {
			item.RetryUntilMS = v.until.UnixMilli()
		}
		result = append(result, item)
	}
	return result
}

// Retry 原子取出未曾发送的过期草稿，仅发起一次新的逐条审批。
func (m BridgeMessenger) Retry(ctx context.Context, id string) error {
	a := m.Collaboration.Approvals
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.draining || ctx.Err() != nil {
		return errors.New("正在退出")
	}
	for i := range a.results {
		v := &a.results[i]
		if v.ID != id || v.retry == nil || time.Now().After(v.until) {
			continue
		}
		retry := v.retry
		v.retry = nil
		v.Status = "resubmitted"
		a.activeRetries++
		a.retries.Add(1)
		go func() {
			defer a.retries.Done()
			defer func() { a.mu.Lock(); a.activeRetries--; a.mu.Unlock(); a.changed() }()
			if err := retry(ctx); err != nil {
				a.record(id, "retry_stopped", nil)
			}
		}()
		return nil
	}
	return errors.New("该草稿已处理或不可重审")
}

// delivered 按发送回执判断结果，平台未返回消息 ID 时不得安全重试。
func (a *Approvals) delivered(id, messageID string) {
	if messageID != "" {
		a.record(id, "sent", nil)
	} else {
		a.record(id, "unknown", nil)
	}
}

// ActiveRetries 返回仍在准备、等待审核或发送的独立重审请求数。
func (a *Approvals) ActiveRetries() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.activeRetries
}

// DrainRetries 在等待退出时同时关闭重审入口，原有审批仍可继续处理。
func (a *Approvals) DrainRetries() {
	a.mu.Lock()
	a.draining = true
	a.mu.Unlock()
	a.retries.Wait()
}
