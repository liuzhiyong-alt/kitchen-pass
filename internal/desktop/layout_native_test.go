//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"github.com/wailsapp/wails/v3/pkg/application"
	"testing"
)

// TestFitWindow 验证负坐标副屏、拔屏恢复和损坏布局处理。
func TestFitWindow(t *testing.T) {
	primary := &application.Screen{IsPrimary: true, WorkArea: application.Rect{Y: 24, Width: 1024, Height: 700}}
	second := &application.Screen{WorkArea: application.Rect{X: -1400, Width: 1400, Height: 1000}}
	saved := application.Rect{X: -1200, Y: 30, Width: 1100, Height: 760}
	if got, ok := fitWindow(saved, []*application.Screen{primary, second}); !ok || got != saved {
		t.Fatal(got)
	}
	if got, ok := fitWindow(saved, []*application.Screen{primary}); !ok || got != primary.WorkArea {
		t.Fatal(got)
	}
	if _, ok := fitWindow(application.Rect{}, []*application.Screen{primary}); ok {
		t.Fatal("不应加载损坏的尺寸")
	}
}
