//go:build !headless && (windows || (darwin && cgo))

package desktop

import (
	"runtime"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Run 在主线程运行 Wails 原生桌面事件循环。调用之前须启动本机 HTTP 服务。
func Run(rawURL string, hooks Hooks) error {
	base, err := validateURL(rawURL)
	if err != nil {
		return err
	}
	h := &nativeHost{hooks: hooks, done: make(chan struct{})}
	args, profile := evidenceOptions()
	h.app = application.New(application.Options{
		Name: "Kitchen Pass", Icon: appIcon,
		Mac:        application.MacOptions{ActivationPolicy: application.ActivationPolicyRegular},
		Windows:    application.WindowsOptions{DisableQuitOnLastWindowClosed: true, AdditionalBrowserArgs: args, WebviewUserDataPath: profile},
		ShouldQuit: h.shouldQuit,
		OnShutdown: h.shutdown,
	})
	h.window = h.app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "main", Title: "Kitchen Pass", URL: base.String(), Width: 1160, Height: 780, MinWidth: 800, MinHeight: 540,
		Mac: application.MacWindow{
			TitleBar:           application.MacTitleBarHiddenInset,
			CollectionBehavior: application.MacWindowCollectionBehaviorMoveToActiveSpace | application.MacWindowCollectionBehaviorFullScreenPrimary,
		},
	})
	h.bindWindow()
	h.bindTray(func() string { return hooks.mcpAddress(base) })
	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		h.running.Store(true)
		h.restoreLayout()
		active.Store(&actions{show: h.show, stop: h.stop, openBrowser: h.app.Browser.OpenURL})
		go h.refreshTray()
	})
	defer h.shutdown()
	return h.app.Run()
}

// nativeHost 维护原生控件及其生命周期；业务状态由 Hooks 提供。
type nativeHost struct {
	app                                   *application.App
	window                                *application.WebviewWindow
	tray                                  *application.SystemTray
	summary, pause, version               *application.MenuItem
	hooks                                 Hooks
	last                                  Status
	done                                  chan struct{}
	running, closing, quitting, allowQuit atomic.Bool
}

// bindWindow 拦截窗口关闭；macOS 全屏窗口必须退出全屏后再隐藏。
func (h *nativeHost) bindWindow() {
	// 只保存正常窗口。拖拽结束后再读尺寸，避免连续写磁盘。
	var revision atomic.Uint64
	for _, event := range []events.WindowEventType{events.Common.WindowDidResize, events.Common.WindowDidMove} {
		h.window.OnWindowEvent(event, func(*application.WindowEvent) {
			id := revision.Add(1)
			time.AfterFunc(350*time.Millisecond, func() {
				if h.running.Load() && revision.Load() == id {
					application.InvokeAsync(h.saveLayout)
				}
			})
		})
	}
	h.window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if h.allowQuit.Load() {
			return
		}
		e.Cancel()
		application.InvokeAsync(h.closeWindow)
	})
	if runtime.GOOS == "darwin" {
		// 全屏过渡中收到关窗时，AppKit 会忽略首次退出请求。完成进入后再检查一次。
		h.window.OnWindowEvent(events.Mac.WindowDidEnterFullScreen, func(*application.WindowEvent) {
			application.InvokeAsync(func() {
				if h.running.Load() && h.closing.Load() && h.window.IsFullscreen() {
					h.window.UnFullscreen()
				}
			})
		})
		h.window.OnWindowEvent(events.Mac.WindowDidExitFullScreen, func(*application.WindowEvent) { application.InvokeAsync(h.finishClosing) })
		h.app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) { h.show() })
	}
}

// closeWindow 在原生线程处理关窗，保证 AppKit 的激活策略只在主线程修改。
func (h *nativeHost) closeWindow() {
	if h.allowQuit.Load() || h.closing.Load() {
		return
	}
	if runtime.GOOS == "darwin" && h.window.IsFullscreen() {
		h.closing.Store(true)
		h.window.UnFullscreen()
		time.AfterFunc(3*time.Second, func() {
			if h.running.Load() {
				application.InvokeAsync(h.finishClosing)
			}
		})
		return
	}
	h.hide()
}

// finishClosing 只在本次退出全屏仍处于待隐藏状态时关窗，避免误隐藏重新唤出的窗口。
func (h *nativeHost) finishClosing() {
	if h.running.Load() && h.closing.Swap(false) {
		h.hide()
	}
}

// hide 隐藏窗口但保留 HTTP 和 Bot 服务。
func (h *nativeHost) hide() { h.saveLayout(); h.window.Hide(); setDockVisible(false) }

// show 在原生线程恢复、显示并聚焦主窗口。
func (h *nativeHost) show() {
	if !h.running.Load() {
		return
	}
	application.InvokeAsync(func() {
		if !h.running.Load() {
			return
		}
		h.closing.Store(false)
		setDockVisible(true)
		if h.window.IsMinimised() {
			h.window.Restore()
		}
		h.window.Show().Focus()
		if h.hooks.Show != nil {
			go h.hooks.Show()
		}
	})
}

// shouldQuit 将系统退出请求交给业务检查，不在 GUI 线程阻塞。
func (h *nativeHost) shouldQuit() bool {
	if h.allowQuit.Load() {
		return true
	}
	go h.requestQuit()
	return false
}

// requestQuit 串行执行退出检查，拒绝退出时重新呼出主窗口。
func (h *nativeHost) requestQuit() {
	if !h.running.Load() || !h.quitting.CompareAndSwap(false, true) {
		return
	}
	defer h.quitting.Store(false)
	if h.hooks.Quit == nil || h.hooks.Quit() {
		h.stop()
		return
	}
	h.show()
}

// stop 表示退出已由业务层授权，绕过 Wails 的再次确认。
func (h *nativeHost) stop() {
	if h.running.Load() && h.allowQuit.CompareAndSwap(false, true) {
		// 不等待原生退出完成，避免 HTTP 退出请求与 server.Shutdown 互相等待。
		application.InvokeAsync(func() { h.saveLayout(); h.app.Quit() })
	}
}

// shutdown 清理对外控制入口和刷新任务，原生退出时保证主进程获得清理机会。
func (h *nativeHost) shutdown() {
	if h.running.Swap(false) {
		active.Store(nil)
		close(h.done)
		if h.hooks.Shutdown != nil {
			h.hooks.Shutdown()
		}
	}
}
