package gui

import (
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

//go:embed assets/*
var assets embed.FS

// Events 将状态变化分发给同源 SSE 客户端，不缓存历史事件。
type Events struct {
	mu      sync.Mutex
	clients map[chan string]struct{}
}

// NewEvents 创建事件分发器。
func NewEvents() *Events { return &Events{clients: make(map[chan string]struct{})} }

// Publish 通知客户端重新读取权威状态。慢客户端允许丢弃通知。
func (e *Events) Publish(name string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for ch := range e.clients {
		select {
		case ch <- name:
		default:
		}
	}
}

// ServeHTTP 建立 SSE 流，并在连接结束时释放订阅资源。
func (e *Events) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "SSE unavailable", http.StatusInternalServerError)
		return
	}
	ch := make(chan string, 16)
	e.mu.Lock()
	e.clients[ch] = struct{}{}
	e.mu.Unlock()
	defer func() { e.mu.Lock(); delete(e.clients, ch); e.mu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
			fmt.Fprint(w, ": keepalive\n\n")
		case name := <-ch:
			fmt.Fprintf(w, "event: %s\ndata: {}\n\n", name)
		}
		flusher.Flush()
	}
}

// Assets 返回正式静态界面文件，不包含原型演示数据。
func Assets() http.Handler {
	root, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(err)
	}
	return http.FileServer(http.FS(root))
}

// LocalOnly 限制本地管理面访问，拒绝非 loopback、DNS 重绑定和跨来源请求。
func LocalOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		remote, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(remote).IsLoopback() || !loopbackHost(r.Host) {
			http.Error(w, "local access required", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Scheme != "http" || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
				http.Error(w, "origin rejected", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// loopbackHost 只接受本地字面量及 localhost，拒绝任意域名。
func loopbackHost(host string) bool {
	name, _, err := net.SplitHostPort(host)
	if err != nil {
		name = host
	}
	return name == "localhost" || net.ParseIP(name).IsLoopback()
}

// JSON 返回统一接口响应。
func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// Decode 验证 JSON 请求边界并限制请求体大小。
func Decode(w http.ResponseWriter, r *http.Request, value any) error {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return fmt.Errorf("multiple JSON values")
	} else if err != io.EOF {
		return err
	}
	return nil
}

// HTTPServer 设置请求头超时，SSE 连接不设全局写入超时。
func HTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{Addr: addr, Handler: LocalOnly(h), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
}
