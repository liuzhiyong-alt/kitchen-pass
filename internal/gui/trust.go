package gui

import (
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// trust 仅允许本机原生确认授予具体应用、群和机器人的自动回复权限。撤销无需确认。
func (a *API) trust(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Chat, Peer string
		Enabled    *bool
	}
	if r.Header.Get("Origin") != "http://"+r.Host || Decode(w, r, &req) != nil || req.Enabled == nil || req.Chat == "" || req.Peer == "" {
		fail(w, 400, "请选择本机协作群和机器人")
		return
	}
	before := a.Config.Snapshot()
	grant := config.Trust{App: a.Config.Secrets().AppID, Chat: req.Chat, Peer: req.Peer}
	if *req.Enabled {
		notice := trustNotice(before, grant)
		if notice == "" {
			fail(w, 409, "请先开启群、监听和自动处理，选择受监督的 T3 会话，并检查机器人绑定")
			return
		}
		if a.Ops.ConfirmTrust == nil || !a.Ops.ConfirmTrust(r.Context(), notice) {
			fail(w, 403, "未在本机确认机器人自动讨论")
			return
		}
	}
	// 原生窗口打开时不占用配置锁，提交前重新检查所有影响授权的字段。
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if grant.App != a.Config.Secrets().AppID {
		fail(w, 409, "应用已变更")
		return
	}
	err := a.Config.Update(func(c *config.Config) error {
		if *req.Enabled && !reflect.DeepEqual(before, *c) {
			return fmt.Errorf("配置已变更")
		}
		c.Trusted = slices.DeleteFunc(c.Trusted, func(t config.Trust) bool { return t == grant })
		if *req.Enabled {
			c.Trusted = append(c.Trusted, grant)
		}
		return nil
	})
	if err != nil {
		fail(w, 409, "无法保存，请刷新后重试")
		return
	}
	if !*req.Enabled && a.Ops.StopTrusted != nil {
		a.Ops.StopTrusted(grant)
	}
	a.complete(w, "status.changed")
}

// trustNotice 使用当前实际名称及 ID，拒绝重复、缺失和自身身份。
func trustNotice(c config.Config, t config.Trust) string {
	c.Trusted = []config.Trust{t}
	if !c.Trusts(t.App, t.Chat, t.Peer) || !strings.HasPrefix(t.Peer, "ou_") || c.Feishu.BotOpenID == "" || c.Processing.Validate() != nil {
		return ""
	}
	var name, group string
	for _, m := range c.Feishu.Colleagues {
		if m.BotOpenID == t.Peer {
			if name != "" || strings.TrimSpace(m.BotName) == "" {
				return ""
			}
			name = m.BotName
		}
	}
	for _, g := range c.Feishu.AllowedGroups {
		if g.ID == t.Chat && g.Enabled {
			group = g.Name
		}
	}
	if group == "" || name == "" {
		return ""
	}
	return fmt.Sprintf("允许 %s 在 %s (%s) 自动回复 %s (%s) 的提及。\n仅限原话题，每次讨论限 30 分钟，最多自动回复 %d 次。内容将直接发到群里，可能包含会话中的信息。\n目标项目 %s，会话 %s。授权保留至撤销或配置变更，不授予 MCP 主动发消息或 T3 工具权限。", c.Feishu.BotName, group, t.Chat, name, t.Peer, c.Guard.MaxBotTurns, c.Processing.ProjectID, c.Processing.ThreadID)
}
