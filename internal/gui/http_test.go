package gui

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLocalOnly 验证本地管理边界，不依赖浏览器安全策略。
func TestLocalOnly(t *testing.T) {
	h := LocalOnly(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, tc := range []struct {
		name, host, remote, origin string
		want                       int
	}{
		{"本地", "127.0.0.1:18900", "127.0.0.1:41000", "http://127.0.0.1:18900", 204},
		{"跨来源", "127.0.0.1:18900", "127.0.0.1:41000", "https://example.com", 403},
		{"非本机", "127.0.0.1:18900", "192.168.1.2:41000", "", 403},
		{"非本机域名", "example.com:18900", "127.0.0.1:41000", "", 403},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "http://"+tc.host+"/api/listen", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d", w.Code, tc.want)
			}
		})
	}
}

// TestEvents 验证真实 HTTP 客户端能收到 SSE 的状态变化通知。
func TestEvents(t *testing.T) {
	e := NewEvents()
	s := httptest.NewServer(e)
	defer s.Close()
	resp, err := s.Client().Get(s.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal("not SSE")
	}
	e.Publish("topic.updated")
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		if scanner.Text() == "event: topic.updated" {
			return
		}
	}
	t.Fatal("missing event")
}

// TestDecode 验证非法及多余 JSON 不被当作有效请求。
func TestDecode(t *testing.T) {
	for _, body := range []string{`{"unknown":true}`, `{"mode":"full"}{}`, `{"mode":`} {
		r := httptest.NewRequest("POST", "/api/listen", strings.NewReader(body))
		var data struct {
			Mode string `json:"mode"`
		}
		if Decode(httptest.NewRecorder(), r, &data) == nil {
			t.Errorf("accepted %s", body)
		}
	}
}

// TestEmbeddedFrontend 验证实际嵌入资源可读，测试脚本及 Go 源码不随页面暴露。
func TestEmbeddedFrontend(t *testing.T) {
	h := Assets()
	for path, kind := range map[string]string{"/": "text/html", "/scripts/api.js": "javascript", "/scripts/render.js": "javascript", "/scripts/app.js": "javascript", "/scripts/events.js": "javascript", "/scripts/processing.js": "javascript", "/styles/app.css": "text/css", "/styles/processing.css": "text/css", "/tests/ui.test.mjs": "", "/embed.go": ""} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if kind == "" {
			if w.Code != 404 {
				t.Errorf("不应对外提供 %s，实际 %d", path, w.Code)
			}
			continue
		}
		if w.Code != 200 || w.Body.Len() == 0 || !strings.Contains(w.Header().Get("Content-Type"), kind) {
			t.Errorf("资源 %s 状态 %d 类型 %s", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
}
