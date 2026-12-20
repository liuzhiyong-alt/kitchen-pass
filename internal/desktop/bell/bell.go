// Package bell 按同一套 64 单位坐标绘制应用和托盘出餐铃。
package bell

import (
	"image"
	"image/color"
	"math"
)

// Stroke 判断采样点是否落在铃身、顶钮、托盘或底座的圆头描边内。
func Stroke(x, y float64) bool {
	dx := math.Abs(x - 32)
	const radius = 6.5 / 2
	// 半圆下方只保留两个端点的圆帽。
	dome := math.Abs(math.Hypot(dx, y-35) - 18)
	if y > 35 {
		dome = math.Hypot(dx-18, y-35)
	}
	return dome <= radius || math.Hypot(dx, max(11-y, y-17, 0)) <= radius ||
		math.Hypot(max(dx-22, 0), y-43) <= radius || math.Hypot(max(dx-9, 0), y-51) <= radius
}

// Render 将 64 单位坐标转换为指定分辨率，子像素采样保留曲线和透明边缘。
func Render(size int, sample func(x, y float64) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	n := 4
	if size <= 64 {
		n = 8
	}
	for j := range size {
		for i := range size {
			var r, g, b, a int
			for v := range n {
				for u := range n {
					c := sample((float64(i*n+u)+0.5)*64/float64(size*n), (float64(j*n+v)+0.5)*64/float64(size*n))
					r += int(c.R)
					g += int(c.G)
					b += int(c.B)
					a += int(c.A)
				}
			}
			img.SetRGBA(i, j, color.RGBA{uint8(r / (n * n)), uint8(g / (n * n)), uint8(b / (n * n)), uint8(a / (n * n))})
		}
	}
	return img
}
