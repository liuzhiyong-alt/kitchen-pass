package desktop

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

// TestTrayThemes 验证四种状态轮廓不同，明暗主题保持同一透明蒙版。
func TestTrayThemes(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range []Status{{}, {MCPOnly: true}, {Listening: true}, {Listening: true, Connected: true}} {
		light, err := png.Decode(bytes.NewReader(trayIcon(s)))
		if err != nil {
			t.Fatal(err)
		}
		dark, err := png.Decode(bytes.NewReader(renderTray(s, color.RGBA{255, 255, 255, 255})))
		if err != nil {
			t.Fatal(err)
		}
		var mask []byte
		for y := range 32 {
			for x := range 32 {
				r, g, b, a := light.At(x, y).RGBA()
				dr, dg, db, da := dark.At(x, y).RGBA()
				if r|g|b != 0 || dr != a || dg != a || db != a || da != a {
					t.Fatalf("明暗模板不匹配 (%d,%d)", x, y)
				}
				mask = append(mask, byte(a>>8))
			}
		}
		if seen[string(mask)] || mask[0] != 0 || mask[19*32+16] != 255 {
			t.Fatalf("状态轮廓异常: %+v", s)
		}
		seen[string(mask)] = true
	}
}
