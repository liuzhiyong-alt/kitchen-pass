package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

// trayIcon 绘制独立的简洁通行证图案；右下角状态点分别显示在线、暂停和异常。
func trayIcon(s Status) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	body := color.NRGBA{R: 60, G: 60, B: 60, A: 255}
	dot := color.NRGBA{R: 222, G: 86, B: 78, A: 255}
	if s.MCPOnly {
		dot = color.NRGBA{R: 210, G: 210, B: 210, A: 255}
	} else if !s.Listening {
		dot = color.NRGBA{R: 150, G: 150, B: 150, A: 255}
	} else if s.Connected {
		dot = color.NRGBA{R: 55, G: 180, B: 105, A: 255}
	}
	for y := 4; y < 27; y++ {
		for x := 3; x < 28; x++ {
			if (x < 6 || x > 24) && (y < 7 || y > 23) {
				continue
			}
			img.SetNRGBA(x, y, body)
		}
	}
	// 两条白色横线表示通行证内容，状态点使用透明边缘与图案分隔。
	for y := 10; y < 14; y++ {
		for x := 8; x < 23; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	for y := 17; y < 20; y++ {
		for x := 8; x < 17; x++ {
			img.SetNRGBA(x, y, color.NRGBA{255, 255, 255, 255})
		}
	}
	for y := 19; y < 32; y++ {
		for x := 19; x < 32; x++ {
			d := (x-25)*(x-25) + (y-25)*(y-25)
			if d <= 36 {
				img.SetNRGBA(x, y, color.NRGBA{})
			}
			if d <= 25 {
				img.SetNRGBA(x, y, dot)
			}
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
