//go:build darwin && cgo && !headless

package desktop

import (
	"context"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// showConfirmation 在 macOS 保持对话框的生命周期直到实际按钮回调，避免取消后同时出现第二个 Sheet。
func showConfirmation(ctx context.Context, title, message, accept string, finish func(bool)) {
	if ctx.Err() != nil {
		finish(false)
		return
	}
	dialog := application.Get().Dialog.Question().SetTitle(title).SetMessage(message)
	if w, ok := application.Get().Window.GetByName("main"); ok {
		dialog.AttachToWindow(w)
	}
	reject := dialog.AddButton("拒绝").OnClick(func() { finish(false) })
	dialog.SetDefaultButton(reject)
	dialog.SetCancelButton(reject)
	dialog.AddButton(accept).OnClick(func() { finish(ctx.Err() == nil) })
	dialog.Show()
}
