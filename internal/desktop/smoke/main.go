//go:build desktop_smoke && !headless && (windows || (darwin && cgo))

// 命令 smoke 用临时本机页面验证原生窗口的打开、关窗驻留、呼出和退出。
// mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke
package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// main 不加载实际业务配置、不连接飞书、不修改操作系统登录项。
func main() {
	var page, shown, stopped atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			page.Store(true)
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<!DOCTYPE html><title>Kitchen Pass desktop smoke</title><h1>Temporary test page</h1>")
	}))
	defer server.Close()

	go func() {
		// 真实 WebView 请求页面后再模拟关窗和已有实例唤醒。
		waitFor("WebView page loaded", page.Load)
		window, ok := application.Get().Window.GetByName("main")
		if !ok {
			fail("缺少原生窗口")
		}
		waitFor("window visible", window.IsVisible)
		window.Close()
		waitFor("window hidden after close", func() bool { return !window.IsVisible() })
		if !desktop.Show() {
			fail("关窗导致桌面退出")
		}
		waitFor("window shown again", func() bool { return shown.Load() && window.IsVisible() })
		if runtime.GOOS == "darwin" {
			// 全屏关窗必须等 AppKit 完成退出空间的动画，才能正常隐藏和重新激活。
			var entered atomic.Bool
			window.OnWindowEvent(events.Mac.WindowDidEnterFullScreen, func(*application.WindowEvent) { entered.Store(true) })
			for _, stable := range []bool{true, false} {
				shown.Store(false)
				entered.Store(false)
				window.Fullscreen()
				if stable {
					waitFor("entered fullscreen", entered.Load)
				} else {
					waitFor("starting fullscreen", window.IsFullscreen)
				}
				window.Close()
				waitFor("fullscreen closed and hidden", func() bool { return !window.IsFullscreen() && !window.IsVisible() })
				if !desktop.Show() {
					fail("全屏关窗后无法唤醒")
				}
				waitFor("restored on active Space", func() bool { return shown.Load() && window.IsVisible() && !window.IsFullscreen() && window.IsFocused() })
			}
		}
		confirmDialogs()
		if !desktop.Stop() {
			fail("无法请求桌面退出")
		}
	}()
	err := desktop.Run(server.URL, desktop.Hooks{Show: func() { shown.Store(true) }, Shutdown: func() { stopped.Store(true) }})
	fmt.Printf("run=%v shutdown=%v\n", err, stopped.Load())
	if err != nil || !stopped.Load() {
		os.Exit(1)
	}
}

// waitFor 用有限时间等待真实窗口状态，而不是用固定延迟判定成功。
func waitFor(label string, ready func() bool) {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if ready() {
			fmt.Println(label)
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	fail(label)
}

// fail 报告烟测失败并结束测试进程。
func fail(message string) {
	fmt.Fprintln(os.Stderr, "FAIL:", message)
	os.Exit(2)
}
