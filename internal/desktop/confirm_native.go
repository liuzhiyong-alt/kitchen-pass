//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"context"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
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

// ConfirmAction 在原生窗口显示一次明确的高影响操作确认，默认按钮为拒绝。
func ConfirmAction(ctx context.Context, title, message, accept string) bool {
	if active.Load() == nil || !confirmationOpen.CompareAndSwap(false, true) {
		return false
	}
	defer confirmationOpen.Store(false)
	result := make(chan bool, 1)
	dialog := application.Get().Dialog.Question().SetTitle("Kitchen Pass · " + title).SetMessage(message)
	if window, ok := application.Get().Window.GetByName("main"); ok {
		dialog.AttachToWindow(window)
	}
	reject := dialog.AddButton("拒绝").OnClick(func() { result <- false })
	dialog.SetDefaultButton(reject)
	dialog.SetCancelButton(reject)
	dialog.AddButton(accept).OnClick(func() { result <- true })
	dialog.Show()
	select {
	case allow := <-result:
		return allow && ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}
