// Package desktop 将本机 HTTP 控制台装入原生窗口，托盘操作交由主进程处理。
package desktop

import (
	"errors"
	"net"
	"net/url"
	"sync/atomic"
)

// ErrUnsupported 表示本构建没有原生桌面环境，调用方可以回退到 headless。
var ErrUnsupported = errors.New("当前构建不支持 Wails 桌面模式")

// Hooks 是桌面层与主进程的接缝。回调可能在后台线程调用，应保证并发安全。
type Hooks struct {
	WindowFile    string        // 当前用户的窗口布局文件，留空不记忆
	Show          func()        // 窗口被呼出后的可选通知
	PauseOrResume func()        // 切换业务监听状态
	CopyMCP       func() string // 返回当前 MCP 地址；桌面层负责写剪贴板
	CheckUpdate   func()        // 触发更新检查
	Quit          func() bool   // 执行退出检查；true 允许退出，false 保留进程
	Status        func() Status // 返回当前业务状态快照，不执行网络请求
	Shutdown      func()        // 原生退出前执行的最终清理，可选且应幂等
}

// Status 驱动托盘状态摘要、图标及暂停/恢复文案。
type Status struct {
	MCPOnly   bool
	Listening bool
	Connected bool
	Summary   string
	Tooltip   string
	Version   string
}

// actions 是原生事件循环就绪后的外部控制入口。
type actions struct {
	show, stop  func()
	openBrowser func(string) error
}

// OpenBrowser 将 GUI 校验过的外链交给已就绪的系统浏览器入口。
func OpenBrowser(target string) error {
	a := active.Load()
	if a == nil {
		return ErrUnsupported
	}
	return a.openBrowser(target)
}

var active atomic.Pointer[actions]

// Show 唤起窗口，供 POST /api/app/show 调用；false 表示桌面尚未就绪。
func Show() bool {
	a := active.Load()
	if a == nil {
		return false
	}
	a.show()
	return true
}

// Stop 在业务层已完成退出确认后结束原生事件循环；不会再次触发 Quit 检查。
func Stop() bool {
	a := active.Load()
	if a == nil {
		return false
	}
	a.stop()
	return true
}

// validateURL 仅允许 HTTP loopback 控制台，不加载外部站点。
func validateURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	ip := net.ParseIP(u.Hostname())
	if u.Scheme != "http" || ip == nil || !ip.IsLoopback() || u.User != nil {
		return nil, errors.New("桌面控制台必须使用本机 HTTP 回环地址")
	}
	return u, nil
}

// currentStatus 提供未接入业务快照时的默认显示。
func (h Hooks) currentStatus() Status {
	if h.Status == nil {
		return Status{Summary: "状态未就绪", Tooltip: "状态未就绪"}
	}
	s := h.Status()
	if s.Summary == "" {
		switch {
		case s.MCPOnly:
			s.Summary = "仅发起模式"
		case !s.Listening:
			s.Summary = "已暂停监听"
		case s.Connected:
			s.Summary = "飞书已连接"
		default:
			s.Summary = "飞书连接异常"
		}
	}
	if s.Tooltip == "" {
		s.Tooltip = s.Summary
	}
	return s
}

// pauseLabel 返回与当前监听状态对应的操作文案。
func (s Status) pauseLabel() string {
	if s.MCPOnly {
		return "仅发起模式不监听"
	}
	if s.Listening {
		return "暂停监听"
	}
	return "恢复监听"
}

// mcpAddress 获取主进程提供的地址；未配置回调时使用控制台同源地址。
func (h Hooks) mcpAddress(base *url.URL) string {
	if h.CopyMCP != nil {
		return h.CopyMCP()
	}
	return base.ResolveReference(&url.URL{Path: "/mcp"}).String()
}
