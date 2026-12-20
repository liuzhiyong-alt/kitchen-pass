package runner

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestIsolatedT3 仅显式指定隔离实例和临时项目时运行，真实调用模型并消耗用量。
func TestIsolatedT3(t *testing.T) {
	origin := os.Getenv("KP_TEST_T3_ORIGIN")
	if origin == "" {
		t.Skip("未指定隔离 T3 实例")
	}
	token, project := os.Getenv("KP_TEST_T3_TOKEN"), os.Getenv("KP_TEST_T3_PROJECT")
	if token == "" || project == "" {
		t.Fatal("请指定隔离授权和项目")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	r := NewT3CodeRunner(T3Options{Origin: origin, BearerToken: token})
	cat, err := r.Catalog(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("项目 %d 模型 %d", len(cat.Projects), len(cat.Models))
	key := fmt.Sprintf("kp-test-%d", time.Now().UnixNano())
	req := TurnRequest{ProjectID: project, RequestID: key, Title: "KP isolated", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL"), Prompt: "Reply exactly KP_ONE without tools."}
	first, err := r.RunTurn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(first.Content) != "KP_ONE" {
		t.Fatal("首轮回显不符")
	}
	// 同一请求不得生成第二条执行记录。
	again, err := r.RunTurn(ctx, req)
	if err != nil || again != first {
		t.Fatalf("重放结果不符 %v", err)
	}
	cat, err = r.Catalog(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("会话 %d 工作树 %d", len(cat.Threads), len(cat.Worktrees))
	req.ThreadID, req.RequestID, req.FreshContext = first.ThreadID, key+"-fresh", true
	req.Prompt = "Reply exactly KP_TWO without tools."
	next, err := r.RunTurn(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if next.ThreadID != first.ThreadID || next.RunID == first.RunID || strings.TrimSpace(next.Content) != "KP_TWO" {
		t.Fatal("新上下文轮次回显不符")
	}
}

// TestIsolatedResume 只读观察专用实例中指定的待审批测试轮次，审批由 T3 界面完成。
func TestIsolatedResume(t *testing.T) {
	origin, thread, run := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_THREAD"), os.Getenv("KP_TEST_T3_RUN")
	if origin == "" || thread == "" || run == "" {
		t.Skip("未指定隔离的审批轮次")
	}
	r := NewT3CodeRunner(T3Options{Origin: origin, BearerToken: os.Getenv("KP_TEST_T3_TOKEN")})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	observed := false
	res, err := r.ResumeTurn(ctx, TurnRequest{ProjectID: os.Getenv("KP_TEST_T3_PROJECT"), ThreadID: thread, Progress: func(_ TurnResponse, waiting bool) error {
		if waiting {
			observed = true
			t.Log("已识别本轮待审批")
		}
		return nil
	}}, run)
	if err != nil || !observed || res.ThreadID != thread || res.RunID != run || strings.TrimSpace(res.Content) != "KP_APPROVED" {
		t.Fatalf("审批恢复失败 waiting=%v err=%v", observed, err)
	}
}

// TestIsolatedWorktrees 从隔离项目基线建立新检出，再通过目录选定同一工作副本。
func TestIsolatedWorktrees(t *testing.T) {
	if os.Getenv("KP_TEST_WORKTREE") != "1" {
		t.Skip("未授权建立临时工作树")
	}
	origin, project, token := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_PROJECT"), os.Getenv("KP_TEST_T3_TOKEN")
	if origin == "" || project == "" || token == "" {
		t.Fatal("缺少临时环境参数")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	defer cancel()
	r := NewT3CodeRunner(T3Options{Origin: origin, BearerToken: token})
	req := TurnRequest{ProjectID: project, Model: os.Getenv("KP_TEST_T3_MODEL"), Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Workspace: "worktree", Worktree: "main", Title: "KP worktree", RequestID: fmt.Sprintf("check-%d", time.Now().UnixNano()), Prompt: "Reply exactly KP_TREE without tools."}
	first, err := r.RunTurn(ctx, req)
	if err != nil || strings.TrimSpace(first.Content) != "KP_TREE" {
		t.Fatal("新检出回显失败", err)
	}
	c, err := r.connect(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	// 读取实际会话路径，防止错误回退到根工作区仍被算作成功。
	var info struct{ Thread threadInfo }
	if err = c.tool(ctx, "t3_thread_read", map[string]any{"threadId": first.ThreadID, "limit": 1}, &info); err != nil || info.Thread.WorktreePath == "" {
		t.Fatal("未取得工作树", err)
	}
	cat, err := r.Catalog(ctx, project)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tree := range cat.Worktrees {
		if sameCheckout(tree.ID, info.Thread.WorktreePath) {
			req.Worktree = tree.ID
			found = true
		}
	}
	if !found {
		t.Fatal("新工作树未出现在目录中")
	}
	req.Workspace, req.RequestID = "existing_worktree", req.RequestID+"-existing"
	second, err := r.RunTurn(ctx, req)
	if err != nil || second.ThreadID == first.ThreadID || strings.TrimSpace(second.Content) != "KP_TREE" {
		t.Fatal("已登记工作副本回显失败", err)
	}
	info.Thread = threadInfo{}
	if err = c.tool(ctx, "t3_thread_read", map[string]any{"threadId": second.ThreadID, "limit": 1}, &info); err != nil || !sameCheckout(info.Thread.WorktreePath, req.Worktree) {
		t.Fatal("实际检出与所选目标不符", err)
	}
}
