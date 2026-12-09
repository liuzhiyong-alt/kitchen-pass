package app

import (
	"io"
	"net"
	"net/http"
	"testing"
)

// TestHTTPHost 验证重新绑定失败保留服务、成功时新端口立即响应。
func TestHTTPHost(t *testing.T) {
	h := NewHTTPHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "kitchen-pass") }))
	defer h.Close()
	first, err := h.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	assert := func(url string) {
		t.Helper()
		r, err := http.Get(url)
		if err != nil {
			t.Fatal(err)
		}
		defer r.Body.Close()
		b, err := io.ReadAll(r.Body)
		if err != nil || string(b) != "kitchen-pass" {
			t.Fatalf("response %s %v", b, err)
		}
	}
	assert(first)
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	if _, err := h.Listen(occupied.Addr().(*net.TCPAddr).Port); err == nil {
		t.Fatal("occupied port accepted")
	}
	assert(first)
	second, err := h.Listen(0)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("port unchanged")
	}
	assert(second)
}
