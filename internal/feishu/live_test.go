package feishu_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
)

// TestLiveTeamReadOnly 仅在显式指定应用目录时核对机器人及已启用群或指定群，不监听、不发送、不写配置。
func TestLiveTeamReadOnly(t *testing.T) {
	dir := os.Getenv("KP_TEST_FEISHU_READONLY_DIR")
	if dir == "" {
		t.Skip("未指定联调目录")
	}
	var sec config.Secrets
	var cfg config.Config
	// 直接读取已保存文件，避免打开配置管理器时迁移用户数据。
	for name, out := range map[string]any{"secrets.json": &sec, "config.json": &cfg} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || json.Unmarshal(data, out) != nil {
			t.Fatal("无法读取", name)
		}
	}
	client, err := feishu.New(feishu.Config{AppID: sec.AppID, AppSecret: sec.AppSecret})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	result, err := client.Test(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Feishu.BotOpenID != "" && cfg.Feishu.BotOpenID != result.Bot.OpenID {
		t.Fatal("本地身份与应用不一致")
	}
	t.Log("可见群数量", len(result.Groups), "已保存机器人身份", cfg.Feishu.BotOpenID != "")
	visible := map[string]bool{}
	for _, g := range result.Groups {
		visible[g.ChatID] = true
	}
	// 允许在开启监听白名单前验证单个可见群，不改动配置或拉取无关群的成员。
	target := os.Getenv("KP_TEST_FEISHU_READONLY_CHAT")
	checked := 0
	for _, g := range cfg.Feishu.AllowedGroups {
		if (target == "" && !g.Enabled) || (target != "" && g.ID != target) {
			continue
		}
		if !visible[g.ID] {
			t.Error("已启用的群对当前应用不可见")
			continue
		}
		members, err := client.ListMembers(ctx, g.ID)
		if err != nil {
			t.Fatal(err)
		}
		if target != "" {
			users, bots, self := 0, 0, false
			for _, member := range members {
				if member.Type == "user" {
					users++
				}
				if member.Type == "app" {
					bots++
					self = self || member.ID == result.Bot.OpenID
				}
			}
			t.Log("用户数", users, "机器人数", bots, "含当前机器人", self)
			if !self {
				t.Error("未在群机器人列表找到当前应用")
			}
		}
		checked++
		t.Log("可读取成员条数", len(members))
	}
	if target != "" && checked == 0 {
		t.Error("未核验指定群，请核对已保存的群列表")
	}
	t.Log("核验成员列表的群数", checked)
}
