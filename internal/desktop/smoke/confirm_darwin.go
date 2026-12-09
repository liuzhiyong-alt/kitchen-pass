//go:build desktop_smoke && !headless && darwin && cgo

package main

// confirmDialogs 的 Windows 数值按钮验收不适用于 macOS，macOS 原生确认需实机验证。
func confirmDialogs() {}
