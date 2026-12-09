//go:build windows && !headless

package desktop

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/sys/windows"
)

const winDialogYes = 6 // Win32 IDYES，x/sys/windows 未定义此返回值常量。

// showConfirmation 使用 Win32 MessageBox 的数值返回值。Wails beta.24 的 Question 回调只识别英文 Yes/No 标签。
func showConfirmation(ctx context.Context, title, message, accept string, finish func(bool)) {
	application.InvokeAsync(func() {
		if ctx.Err() != nil || active.Load() == nil {
			finish(false)
			return
		}
		text, err := windows.UTF16PtrFromString(message + "\n\n选择“是”以" + accept + "；选择“否”取消。")
		if err != nil {
			finish(false)
			return
		}
		caption, err := windows.UTF16PtrFromString(title)
		if err != nil {
			finish(false)
			return
		}
		var owner windows.HWND
		if w, ok := application.Get().Window.GetByName("main"); ok {
			owner = windows.HWND(uintptr(w.NativeWindow()))
		}
		// 默认焦点在否，关闭或失败时绝不授权。
		result, err := windows.MessageBox(owner, text, caption, windows.MB_YESNO|windows.MB_ICONQUESTION|windows.MB_DEFBUTTON2)
		finish(err == nil && result == winDialogYes && ctx.Err() == nil)
	})
}
