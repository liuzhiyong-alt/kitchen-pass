//go:build !headless

package desktop

// setDockVisible 在 Windows 无需调整 Dock；隐藏窗口已从任务栏移除。
func setDockVisible(bool) {}
