//go:build headless || (!windows && (!darwin || !cgo))

package desktop

import "context"

// ConfirmSend 在没有原生确认界面的环境中始终拒绝发送。
func ConfirmSend(context.Context, string, string) bool { return false }

// ConfirmAction 在没有原生界面的环境中始终拒绝高影响操作。
func ConfirmAction(context.Context, string, string, string) bool { return false }
