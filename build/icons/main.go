// 在项目根目录运行 go run ./build/icons，生成 Wails、macOS 和 Windows 图标。
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"log"
	"math"
	"os"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop/bell"
	"github.com/tc-hib/winres"
)

// graphite 为白色铃形添加石墨渐变圆角底，四角保持透明。
func graphite(x, y float64) color.RGBA {
	if math.Hypot(max(math.Abs(x-32)-17, 0), max(math.Abs(y-32)-17, 0)) > 14 {
		return color.RGBA{}
	}
	if bell.Stroke(x, y) {
		return color.RGBA{255, 255, 255, 255}
	}
	shade := uint8(63 - 39*y/64)
	return color.RGBA{shade, shade + 2, shade + 6, 255}
}

// check 生成失败时立即终止，避免将不完整的资源用于发布。
func check(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

// chunk 将 PNG 或整组图标封装成带大端长度的 ICNS 数据块。
func chunk(kind string, data []byte) []byte {
	header := binary.BigEndian.AppendUint32([]byte(kind), uint32(len(data)+8))
	return append(header, data...)
}

// main 按各平台原生尺寸独立栅格化，并生成 Go 链接器自动选用的资源。
func main() {
	var icns bytes.Buffer
	for _, entry := range []struct {
		kind string
		size int
	}{
		{"icp4", 16}, {"icp5", 32}, {"icp6", 64}, {"ic07", 128}, {"ic08", 256}, {"ic09", 512},
		{"ic11", 32}, {"ic12", 64}, {"ic13", 256}, {"ic14", 512}, {"ic10", 1024},
	} {
		var data bytes.Buffer
		check(png.Encode(&data, bell.Render(entry.size, graphite)))
		icns.Write(chunk(entry.kind, data.Bytes()))
		if entry.size == 1024 {
			check(os.WriteFile("internal/desktop/app.png", data.Bytes(), 0644))
		}
	}
	check(os.WriteFile("build/darwin/KitchenPass.icns", chunk("icns", icns.Bytes()), 0644))

	var images []image.Image
	for _, size := range []int{16, 20, 24, 32, 40, 48, 64, 96, 128, 256} {
		images = append(images, bell.Render(size, graphite))
	}
	icon, err := winres.NewIconFromImages(images)
	check(err)
	var ico bytes.Buffer
	check(icon.SaveICO(&ico))
	check(os.WriteFile("build/icons/KitchenPass.ico", ico.Bytes(), 0644))
	var resources winres.ResourceSet
	check(resources.SetIcon(winres.ID(1), icon))
	for _, arch := range []winres.Arch{winres.ArchAMD64, winres.ArchARM64} {
		var obj bytes.Buffer
		check(resources.WriteObject(&obj, arch))
		check(os.WriteFile("icon_windows_"+string(arch)+".syso", obj.Bytes(), 0644))
	}
}
