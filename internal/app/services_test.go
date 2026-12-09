package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
)

// TestRecheckErrorVisible 认证失败时显示真实探测错误，而不是覆盖为执行能力限制。
func TestRecheckErrorVisible(t *testing.T) {
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", "")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) }))
	defer s.Close()
	cfg, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err = cfg.Update(func(c *config.Config) error { c.Runner.T3Origin = s.URL; return nil }); err != nil {
		t.Fatal(err)
	}
	services := NewServices(context.Background(), cfg, gui.NewEvents(), false)
	if err = services.Recheck(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := services.Health()
	if h.T3Ready || h.T3Connected || h.T3Detail == "" || h.T3Detail == "执行后端不具备可验证的只读隔离，已拒绝执行" {
		t.Fatalf("wrong health: %+v", h)
	}
}
