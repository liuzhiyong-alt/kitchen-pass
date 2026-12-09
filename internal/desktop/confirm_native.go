//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"context"
	"sync"
	"sync/atomic"
)

var confirmationOpen atomic.Bool

// ConfirmSend 仅通过原生对话框接收用户确认。同源 HTTP 请求本身不能授权外发。
func ConfirmSend(ctx context.Context, target, content string) bool {
	chars := []rune(content)
	if len(chars) > 1200 {
		content = string(chars[:1200]) + "\n…（完整内容见总览）"
	}
	return ConfirmAction(ctx, "确认发送", target+"\n\n"+content, "确认发送")
}

// ConfirmAction 在原生窗口显示明确确认，取消请求立即拒绝，但保留窗口互斥直到对话框真正关闭。
func ConfirmAction(ctx context.Context, title, message, accept string) bool {
	if ctx.Err() != nil || active.Load() == nil || !confirmationOpen.CompareAndSwap(false, true) {
		return false
	}
	result := make(chan bool, 1)
	var once sync.Once
	finish := func(allow bool) { once.Do(func() { confirmationOpen.Store(false); result <- allow }) }
	showConfirmation(ctx, "Kitchen Pass · "+title, message, accept, finish)
	select {
	case allow := <-result:
		return allow && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
