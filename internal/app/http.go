// Package app 负责本地 HTTP 服务的监听生命周期。
package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
)

// HTTPHost 管理一个活动的 loopback 监听器。端口切换先成功绑定新端口，再退休旧监听器。
type HTTPHost struct {
	mu       sync.Mutex
	server   *http.Server
	listener net.Listener
	handler  http.Handler
}

// NewHTTPHost 创建本地服务管理器，尚未开始监听。
func NewHTTPHost(handler http.Handler) *HTTPHost { return &HTTPHost{handler: handler} }

// Listen 建立新端口，若绑定失败则保留当前监听器。返回实际监听 URL。
func (h *HTTPHost) Listen(port int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listener != nil && h.listener.Addr().(*net.TCPAddr).Port == port {
		return "http://" + h.listener.Addr().String(), nil
	}
	// 先绑定以保证新端口可用，失败不影响在用端口。
	ln, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return "", err
	}
	srv := gui.HTTPServer(ln.Addr().String(), h.handler)
	old := h.server
	h.server = srv
	h.listener = ln
	go func() { _ = srv.Serve(ln) }()
	if old != nil {
		go retire(old)
	}
	return "http://" + ln.Addr().String(), nil
}

// URL 返回当前监听地址。
func (h *HTTPHost) URL() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.listener == nil {
		return ""
	}
	return "http://" + h.listener.Addr().String()
}

// Close 停止监听，限时等待常规请求后强制关闭 SSE 等长连接。
func (h *HTTPHost) Close() {
	h.mu.Lock()
	srv := h.server
	h.server = nil
	h.listener = nil
	h.mu.Unlock()
	if srv != nil {
		retire(srv)
	}
}

// retire 给正在处理的请求短暂完成时间，之后关闭长连接。
func retire(s *http.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		_ = s.Close()
	}
}
