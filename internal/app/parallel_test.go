package app

import (
	"context"
	"crypto/rand"
	"os"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// TestIsolatedParallel 仅连接显式指定的隔离 T3，要求两个不同的已确认轮次同时处于等待结果状态。
func TestIsolatedParallel(t *testing.T) {
	origin, project := os.Getenv("KP_TEST_T3_ORIGIN"), os.Getenv("KP_TEST_T3_PROJECT")
	if origin == "" || project == "" {
		t.Skip("未指定隔离 T3 项目")
	}
	t.Setenv("KITCHEN_PASS_T3_MCP_TOKEN", os.Getenv("KP_TEST_T3_TOKEN"))
	for _, mode := range []string{"topic", "new"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			cfg, err := config.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err = cfg.Update(func(c *config.Config) error {
				c.Runner.T3Origin = origin
				c.Feishu.BotOpenID = "self"
				c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "group", Enabled: true}}
				c.Feishu.Colleagues = []config.Colleague{{ID: "peer", Name: "测试", UserOpenID: "peer"}}
				c.Guard.SystemPrompt = ""
				c.Processing = config.Processing{Enabled: true, Strategy: mode, ProjectID: project, Workspace: "root", Provider: os.Getenv("KP_TEST_T3_PROVIDER"), Model: os.Getenv("KP_TEST_T3_MODEL")}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
			defer cancel()
			db, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			engine := bridge.New(cfg, db, bridge.Options{Runner: NewServices(ctx, cfg, gui.NewEvents(), false)})
			defer engine.Close(ctx)
			for _, id := range []string{"A", "B"} {
				e := bridge.Event{MessageID: rand.Text(), ThreadID: id, RootMessageID: id, ChatID: "group", SenderID: "peer", SenderType: "user", Mentions: []string{"self"}, Content: "Reply exactly KP_" + id + " without tools.", Timestamp: time.Now().UnixMilli()}
				if d, err := engine.Handle(ctx, e); err != nil || d != bridge.Accepted {
					t.Fatal(d, err)
				}
			}
			// 每次整表读取同一时点的两条记录，排除只排队未提交或者先后完成的情况。
			overlap := false
			for ctx.Err() == nil {
				rows, err := db.ListThreads(ctx, store.TopicFilter{})
				if err != nil {
					t.Fatal(err)
				}
				if len(rows) == 2 && rows[0].T3RunID != "" && rows[1].T3RunID != "" {
					overlap = rows[0].T3Pending != "" && rows[1].T3Pending != "" && rows[0].T3RunID != rows[1].T3RunID && rows[0].T3ThreadID != rows[1].T3ThreadID
					break
				}
				time.Sleep(25 * time.Millisecond)
			}
			if err = engine.WaitIdle(ctx); err != nil {
				t.Fatal(err)
			}
			if !overlap {
				t.Fatal("没有同时在途的独立轮次")
			}
			for _, id := range []string{"A", "B"} {
				ms, err := db.ListTopicMessages(ctx, id, 0)
				if err != nil || len(ms) != 2 || ms[1].Content != "[未发送] KP_"+id {
					t.Fatal("草稿未正确归属", id, err)
				}
			}
		})
	}
}
