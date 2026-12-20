package runner

import (
	"bytes"
	"context"
	"crypto/rand"
	"image"
	"image/color"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

// TestIsolatedLaunchImage 用新建会话首轮识别测试色块，核实真实 T3 能接收启动附件。
func TestIsolatedLaunchImage(t *testing.T) {
	origin, project := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_PROJECT")
	if origin == "" || project == "" {
		t.Skip("仅限隔离 T3 实例")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	r := NewT3CodeRunner(T3Options{Origin: origin, BearerToken: os.Getenv("KP_TEST_T3_TOKEN")})
	img := image.NewRGBA(image.Rect(0, 0, 128, 128))
	for y := range 128 {
		for x := range 128 {
			img.SetRGBA(x, y, color.RGBA{B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	res, err := r.RunTurn(ctx, TurnRequest{ProjectID: project, RequestID: rand.Text(), Workspace: "root", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL"), Images: [][]byte{buf.Bytes()}, Prompt: "只回复图片主要颜色的英文单词，大写，不用工具。"})
	if err != nil || strings.TrimSpace(res.Content) != "BLUE" || res.ThreadID == "" {
		t.Fatal("图片首轮识别失败", err)
	}
}
