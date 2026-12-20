//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"encoding/json"
	"os"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// fitWindow 保留原显示器上的位置。显示器移除后，将窗口移入主屏可用区域。
func fitWindow(saved application.Rect, screens []*application.Screen) (application.Rect, bool) {
	if saved.Width < 800 || saved.Height < 540 {
		return application.Rect{}, false
	}
	var area application.Rect
	for _, screen := range screens {
		work := screen.WorkArea
		if work.Width < 800 || work.Height < 540 {
			continue
		}
		if screen.IsPrimary || area.Width == 0 {
			area = work
		}
		if saved.X >= work.X && saved.X < work.X+work.Width && saved.Y >= work.Y && saved.Y < work.Y+work.Height {
			area = work
			break
		}
	}
	if area.Width == 0 {
		return application.Rect{}, false
	}
	saved.Width = min(saved.Width, area.Width)
	saved.Height = min(saved.Height, area.Height)
	saved.X = max(area.X, min(saved.X, area.X+area.Width-saved.Width))
	saved.Y = max(area.Y, min(saved.Y, area.Y+area.Height-saved.Height))
	return saved, true
}

// restoreLayout 在窗口创建并加载显示器信息后恢复布局。文件损坏时保留默认尺寸。
func (h *nativeHost) restoreLayout() {
	if h.hooks.WindowFile == "" {
		return
	}
	data, err := os.ReadFile(h.hooks.WindowFile)
	var saved application.Rect
	if err != nil || json.Unmarshal(data, &saved) != nil {
		return
	}
	if bounds, ok := fitWindow(saved, h.app.Screen.GetAll()); ok {
		h.window.SetBounds(bounds)
	}
}

// saveLayout 不记录最小化、全屏和最大化产生的临时尺寸。
func (h *nativeHost) saveLayout() {
	if !h.running.Load() || h.hooks.WindowFile == "" || !h.window.IsVisible() || h.window.IsMinimised() || h.window.IsMaximised() || h.window.IsFullscreen() {
		return
	}
	bounds := h.window.Bounds()
	if bounds.Width < 800 || bounds.Height < 540 {
		return
	}
	data, err := json.Marshal(bounds)
	if err == nil {
		_ = os.WriteFile(h.hooks.WindowFile, data, 0600)
	}
}
