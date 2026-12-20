//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"image/color"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// bindTray 将操作菜单映射到 Hooks，不重复实现业务或 HTTP 接口。
func (h *nativeHost) bindTray(mcpAddress func() string) {
	h.last = h.hooks.currentStatus()
	menu := h.app.NewMenu()
	menu.Add("打开主界面").OnClick(func(*application.Context) { h.show() })
	h.summary = menu.Add(h.last.Summary).SetEnabled(false)
	h.pause = menu.Add(h.last.pauseLabel()).SetEnabled(!h.last.MCPOnly && h.hooks.PauseOrResume != nil).OnClick(func(*application.Context) { h.hooks.PauseOrResume() })
	menu.Add("复制 MCP 地址").OnClick(func(*application.Context) {
		if addr := mcpAddress(); addr != "" {
			h.app.Clipboard.SetText(addr)
		}
	})
	menu.Add("检查更新").SetEnabled(h.hooks.CheckUpdate != nil).OnClick(func(*application.Context) { h.hooks.CheckUpdate() })
	h.version = menu.Add(versionLabel(h.last.Version)).SetEnabled(false)
	menu.AddSeparator()
	menu.Add("退出").OnClick(func(*application.Context) { h.requestQuit() })
	h.tray = h.app.SystemTray.New()
	h.setTrayIcon(h.last)
	h.tray.SetMenu(menu)
	h.tray.SetTooltip(h.last.Tooltip)
	h.tray.OnClick(h.show).OnRightClick(h.tray.OpenMenu)
}

// refreshTray 每秒读取轻量业务状态，仅在内容改变时更新原生控件。
func (h *nativeHost) refreshTray() {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-h.done:
			return
		case <-ticker.C:
			next := h.hooks.currentStatus()
			if h.running.Load() {
				application.InvokeAsync(func() { h.updateTray(next) })
			}
		}
	}
}

// updateTray 在原生线程刷新菜单及 Tooltip，以图标变化反映连接状态。
func (h *nativeHost) updateTray(next Status) {
	if !h.running.Load() || h.last == next {
		return
	}
	if next.MCPOnly != h.last.MCPOnly || next.Listening != h.last.Listening || next.Connected != h.last.Connected {
		h.setTrayIcon(next)
	}
	h.summary.SetLabel(next.Summary)
	h.pause.SetLabel(next.pauseLabel()).SetEnabled(!next.MCPOnly && h.hooks.PauseOrResume != nil)
	h.version.SetLabel(versionLabel(next.Version))
	h.tray.SetTooltip(next.Tooltip)
	h.last = next
}

// versionLabel 版本未知时保留明确文案。
func versionLabel(version string) string {
	if version == "" {
		return "Kitchen Pass"
	}
	return "版本 " + version
}

// setTrayIcon 更新原生模板或同时替换 Windows 两种主题的图标，避免切换主题后显示旧状态。
func (h *nativeHost) setTrayIcon(s Status) {
	if runtime.GOOS == "darwin" {
		h.tray.SetTemplateIcon(trayIcon(s))
		return
	}
	h.tray.SetIcon(trayIcon(s)).SetDarkModeIcon(renderTray(s, color.RGBA{255, 255, 255, 255}))
}
