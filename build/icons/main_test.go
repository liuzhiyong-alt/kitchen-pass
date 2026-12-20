package main

import (
	"bytes"
	"encoding/binary"
	"os"
	"testing"

	"github.com/tc-hib/winres"
)

// TestWindowsIcon 检查 ICO 尺寸，并在指定发布产物时回读链接后的 PE 资源。
func TestWindowsIcon(t *testing.T) {
	ico, err := os.ReadFile("KitchenPass.ico")
	if err != nil {
		t.Fatal(err)
	}
	sizes := []byte{0, 128, 96, 64, 48, 40, 32, 24, 20, 16} // ICO 用零表示 256。
	if int(binary.LittleEndian.Uint16(ico[4:])) != len(sizes) {
		t.Fatal("图标数量不符")
	}
	for i, size := range sizes {
		entry := ico[6+i*16:]
		if entry[0] != size || entry[1] != size {
			t.Fatalf("第 %d 个图标尺寸不符: %d", i, entry[0])
		}
	}
	path := os.Getenv("KITCHEN_PASS_TEST_EXE")
	if path == "" {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	resources, err := winres.LoadFromEXE(f)
	if err != nil {
		t.Fatal(err)
	}
	icon, err := resources.GetIcon(winres.ID(1))
	if err != nil {
		t.Fatal(err)
	}
	var actual bytes.Buffer
	if err := icon.SaveICO(&actual); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual.Bytes(), ico) {
		t.Fatal("发布文件图标与 ICO 不一致")
	}
}

// TestMacIcon 检查 ICNS 中的 Retina 图像与 Wails 使用的高清 PNG 一致。
func TestMacIcon(t *testing.T) {
	data, err := os.ReadFile("../darwin/KitchenPass.icns")
	if err != nil {
		t.Fatal(err)
	}
	app, err := os.ReadFile("../../internal/desktop/app.png")
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 8 || string(data[:4]) != "icns" || int(binary.BigEndian.Uint32(data[4:])) != len(data) {
		t.Fatal("ICNS 文件头无效")
	}
	// 按块长度读取，避免把 PNG 内部的数据误识别成尺寸标签。
	for data = data[8:]; len(data) >= 8; {
		size := int(binary.BigEndian.Uint32(data[4:]))
		if size < 8 || size > len(data) {
			t.Fatal("ICNS 数据块长度无效")
		}
		if string(data[:4]) == "ic10" && bytes.Equal(data[8:size], app) {
			return
		}
		data = data[size:]
	}
	t.Fatal("缺少与应用一致的 1024 像素图标")
}
