package desktop

import (
	"bytes"
	"image/png"
	"testing"
)

// TestStatus 验证状态摘要、菜单文案和托盘状态图标三个关键用户可见结果。
func TestStatus(t *testing.T) {
	var previous []byte
	for _, tc := range []struct {
		status         Status
		summary, label string
	}{
		{Status{}, "已暂停监听", "恢复监听"},
		{Status{MCPOnly: true}, "仅发起模式", "仅发起模式不监听"},
		{Status{Listening: true}, "飞书连接异常", "暂停监听"},
		{Status{Listening: true, Connected: true}, "飞书已连接", "暂停监听"},
	} {
		s := (Hooks{Status: func() Status { return tc.status }}).currentStatus()
		if s.Summary != tc.summary || s.Tooltip != tc.summary || s.pauseLabel() != tc.label {
			t.Fatalf("错误状态: %+v", s)
		}
		icon := trayIcon(s)
		if bytes.Equal(icon, previous) {
			t.Fatal("状态变化未反映在图标中")
		}
		image, err := png.Decode(bytes.NewReader(icon))
		if err != nil || image.Bounds().Dx() != 32 {
			t.Fatalf("错误图标: %v", err)
		}
		previous = icon
	}
}

// TestURL 验证桌面只加载本机页面，且正确解析 MCP 地址。
func TestURL(t *testing.T) {
	for _, raw := range []string{"https://example.com", "http://192.0.2.1:18900", "file:///tmp/page", "http://user@127.0.0.1:18900"} {
		if _, err := validateURL(raw); err == nil {
			t.Fatalf("接受外部或非法地址: %s", raw)
		}
	}
	u, err := validateURL("http://127.0.0.1:18900/?mode=desktop")
	if err != nil {
		t.Fatal(err)
	}
	if got := (Hooks{}).mcpAddress(u); got != "http://127.0.0.1:18900/mcp" {
		t.Fatal(got)
	}
	if got := (Hooks{CopyMCP: func() string { return "http://127.0.0.1:19000/mcp" }}).mcpAddress(u); got != "http://127.0.0.1:19000/mcp" {
		t.Fatal(got)
	}
}

// TestActions 验证外部唤醒和退出在未就绪时明确反馈，且在就绪后调用对应动作。
func TestActions(t *testing.T) {
	if Show() || Stop() {
		t.Fatal("未启动桌面却报告成功")
	}
	var shown, stopped bool
	active.Store(&actions{show: func() { shown = true }, stop: func() { stopped = true }})
	defer active.Store(nil)
	if !Show() || !shown || !Stop() || !stopped {
		t.Fatal("桌面控制动作未执行")
	}
}
