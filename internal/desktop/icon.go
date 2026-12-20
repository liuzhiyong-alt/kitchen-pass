package desktop

import (
	"bytes"
	_ "embed"
	"image/color"
	"image/png"
	"math"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop/bell"
)

// 应用图标独立于连接状态，避免 Dock 和任务栏使用低分辨率托盘图。
//
//go:embed app.png
var appIcon []byte

// trayIcon 返回浅色背景用的单色模板，macOS 由系统根据菜单栏背景着色。
func trayIcon(s Status) []byte { return renderTray(s, color.RGBA{A: 255}) }

// renderTray 放大铃身并为底部状态标记留出空间。
func renderTray(s Status, ink color.RGBA) []byte {
	img := bell.Render(32, func(x, y float64) color.RGBA {
		if (y < 46 && bell.Stroke((x-32)*0.85+32, y+4)) || statusMark(s, x-32, y-54) {
			return ink
		}
		return color.RGBA{}
	})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		panic(err)
	}
	return buf.Bytes()
}

// statusMark 以底座中心为原点，用右箭头、暂停、叉号和横线区分状态。
func statusMark(s Status, x, y float64) bool {
	dx, dy := math.Abs(x), math.Abs(y)
	switch {
	case s.MCPOnly:
		return (x >= -11 && x <= 7 && dy <= 2.5) || (math.Abs(x+dy-9) <= 3.5 && dy <= 7)
	case !s.Listening:
		return dx >= 2 && dx <= 8 && dy <= 6
	case !s.Connected:
		return math.Abs(dx-dy) <= 3.5 && dx+dy <= 13
	default:
		return math.Hypot(max(dx-9, 0), dy) <= 3.25
	}
}
