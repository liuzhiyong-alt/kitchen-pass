package runner

import (
	"context"
	"strings"
	"testing"
	"time"
)

// TestCatalogModelTimeout 通过本机 HTTP 服务模拟模型目录挂起，项目及会话仍应可供选择。
func TestCatalogModelTimeout(t *testing.T) {
	// 阻塞到客户端主动超时，结束后释放服务端请求。
	release := make(chan struct{})
	defer close(release)
	r := toolServer(t, func(name string, _ map[string]any) string {
		switch name {
		case "t3_project_list":
			return `{"projects":[{"id":"p","workspaceRoot":"/root"}]}`
		case "t3_thread_list":
			return `{"threads":[{"threadId":"t","projectId":"p"}]}`
		case "t3_worktree_list":
			return `{"refs":[]}`
		case "orchestrator_capabilities":
			<-release
			return `{"code":"timeout"}`
		default:
			t.Error(name)
			return "{}"
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	cat, err := r.Catalog(ctx, "p")
	if err != nil || len(cat.Projects) != 1 || len(cat.Threads) != 1 || cat.Threads[0].ID != "t" || !strings.Contains(cat.ModelWarning, "刷新") {
		t.Fatal(cat, err)
	}
}

// TestCatalogParentDeadline 已取得项目时，剩余预算不足也须保留候选。
func TestCatalogParentDeadline(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	r := toolServer(t, func(name string, _ map[string]any) string {
		if name == "t3_project_list" {
			return `{"projects":[{"id":"p"}]}`
		}
		if name == "orchestrator_capabilities" {
			<-release
			return "{}"
		}
		t.Error(name)
		return "{}"
	})
	ctx, cancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer cancel()
	cat, err := r.Catalog(ctx, "")
	if err != nil || len(cat.Projects) != 1 || cat.ModelWarning == "" {
		t.Fatal(cat, err)
	}
}
