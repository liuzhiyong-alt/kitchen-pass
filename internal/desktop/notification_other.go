//go:build headless || (!windows && (!darwin || !cgo))

package desktop

import "errors"

// Notify 在无桌面环境返回明确不可用状态。
func Notify(string, string) error { return errors.New("原生桌面通知不可用") }

// NotifyTopic 在无桌面环境下沿用普通通知的错误提示。
func NotifyTopic(title, body, threadID string) error { return Notify(title, body) }
