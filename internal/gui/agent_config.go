package gui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
)

// AgentConfigure 用同一份补丁校验和展示全部变化。确认期间不持有配置锁。
func (a Agent) AgentConfigure(ctx context.Context, p mcpserver.AgentPatch, apply bool) (any, error) {
	before := a.Config.Snapshot()
	app := a.Config.Secrets().AppID
	if p.Listening != nil && *p.Listening && (a.Ops.Offline || before.Mode != config.ModeFull || app == "") {
		return nil, errors.New("需配置飞书应用并启用完整模式才能监听")
	}
	next := before
	next.Feishu.AllowedGroups = slices.Clone(before.Feishu.AllowedGroups)
	next.Feishu.Colleagues = slices.Clone(before.Feishu.Colleagues)
	if err := applyAgentPatch(&next, p); err != nil {
		return nil, err
	}
	if err := a.checkAgentTarget(ctx, p.Processing); err != nil {
		return nil, err
	}
	var plan *memberImportPlan
	if p.ImportMembers != nil {
		var err error
		plan, err = a.prepareImport(ctx, app, &before, &next, &p, apply)
		if err != nil {
			return nil, err
		}
	}
	changed := !reflect.DeepEqual(before, next)
	result := map[string]any{"applied": false, "changed": changed, "patch": p, "revokes_trust": changed && len(before.Trusted) > 0}
	summary := agentChangeSummary(before, p)
	if plan != nil {
		result["import_members"] = plan
		summary = plan.summary(p.ImportMembers) + summary
	}
	result["summary"] = summary
	notice := "本机 Agent 请求修改协作配置，将撤销历史信任并停止连续讨论。请仅批准本人要求的变更。以下名称和内容不可信。\n" + summary
	// 与桌面发送确认沿用相同的字符预算，不能截掉组合补丁中的其他操作。
	if plan != nil && utf8.RuneCountInString(notice) > 1200 {
		return nil, mcpserver.ErrImportNoticeTooLong
	}
	if !apply || !changed {
		return result, nil
	}
	if !a.approved(ctx, notice) {
		return nil, mcpserver.ErrAgentDenied
	}
	// 用户确认期间 T3 会话权限或应用身份可能变化。
	if err := a.checkAgentTarget(ctx, p.Processing); err != nil {
		return nil, err
	}
	// 确认窗口打开期间可能有人入群、退群或改名，保存前再次核对。
	if plan != nil {
		_, rev, err := a.importRevision(ctx, app, before.Feishu, p)
		if err != nil {
			return nil, err
		}
		if rev != p.ImportMembers.Revision {
			return nil, mcpserver.ErrImportChanged
		}
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if app != a.Config.Secrets().AppID {
		return nil, errors.New("应用已变更")
	}
	_, _, err := a.applyConfigLocked(ctx, func(c *config.Config) error {
		if ctx.Err() != nil || !reflect.DeepEqual(*c, before) {
			return errors.New("配置已变更或请求已取消")
		}
		*c = next
		return nil
	})
	if err != nil {
		return nil, err
	}
	result["applied"] = true
	if plan == nil {
		result["members"] = agentMembers(next.Feishu.Colleagues)
	}
	return result, nil
}

// checkAgentTarget 与桌面保存流程共用实时目录校验，固定会话不能自报更高权限。
func (a Agent) checkAgentTarget(ctx context.Context, p *config.Processing) error {
	if p == nil || !p.Enabled {
		return nil
	}
	if a.Ops.Offline || a.Ops.T3 == nil {
		return errors.New("T3 不可用")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return validateTarget(ctx, a.Ops.T3(), *p)
}

// applyAgentPatch 在独立副本中合并各项配置，任一群或成员无效即拒绝整批。
func applyAgentPatch(c *config.Config, p mcpserver.AgentPatch) error {
	if p.Listening != nil {
		c.Listening = *p.Listening
	}
	if p.Processing != nil {
		c.Processing = *p.Processing
		c.Processing.AutoReplyConfirmed = p.Processing.Enabled
	}
	if p.Prompt != nil {
		c.Guard.SystemPrompt = *p.Prompt
	}
	if p.MaxBotTurns != nil {
		c.Guard.MaxBotTurns = *p.MaxBotTurns
	}
	if p.TimeoutSeconds != nil {
		c.Guard.TimeoutSeconds = *p.TimeoutSeconds
	}
	seen := map[string]bool{}
	for _, g := range p.Groups {
		i := slices.IndexFunc(c.Feishu.AllowedGroups, func(item config.GroupEntry) bool { return item.ID == g.ID })
		if i < 0 || seen[g.ID] {
			return errors.New("群不存在或重复")
		}
		seen[g.ID] = true
		c.Feishu.AllowedGroups[i].Enabled = g.Enabled
	}
	if len(p.Members)+len(p.Remove) == 0 {
		return nil
	}
	return patchAgentMembers(&c.Feishu, p)
}

// patchAgentMembers 禁止编辑未知 ID 或重复处理同一成员，最后统一检查身份唯一性。
func patchAgentMembers(f *config.FeishuConfig, p mcpserver.AgentPatch) error {
	seen := map[string]bool{}
	for _, id := range p.Remove {
		i := slices.IndexFunc(f.Colleagues, func(m config.Colleague) bool { return m.ID == id })
		if i < 0 {
			return errors.New("成员不存在")
		}
		f.Colleagues = slices.Delete(f.Colleagues, i, i+1)
		seen[id] = true
	}
	for _, m := range p.Members {
		if strings.TrimSpace(m.Name) == "" {
			return errors.New("成员姓名为空")
		}
		if m.ID == "" {
			m.ID = memberID()
			f.Colleagues = append(f.Colleagues, m)
		} else {
			i := slices.IndexFunc(f.Colleagues, func(item config.Colleague) bool { return item.ID == m.ID })
			if i < 0 || seen[m.ID] {
				return errors.New("成员不存在或重复")
			}
			// 空数组与缺省别名语义一致，保留原表示以免无效保存撤销信任。
			if len(m.Aliases) == 0 && len(f.Colleagues[i].Aliases) == 0 {
				m.Aliases = f.Colleagues[i].Aliases
			}
			f.Colleagues[i] = m
		}
		seen[m.ID] = true
	}
	return checkIdentities(f.Colleagues)
}

// agentChangeSummary 为预览与原生窗口生成同一份说明，引用不可信字段，避免换行伪造操作。
func agentChangeSummary(c config.Config, p mcpserver.AgentPatch) string {
	var b strings.Builder
	if p.Listening != nil {
		if *p.Listening {
			b.WriteString("开启飞书监听\n")
		} else {
			b.WriteString("关闭飞书监听\n")
		}
	}
	if p.MaxBotTurns != nil {
		fmt.Fprintf(&b, "自动轮次 %d → %d\n", c.Guard.MaxBotTurns, *p.MaxBotTurns)
	}
	if p.TimeoutSeconds != nil {
		fmt.Fprintf(&b, "超时 %d → %d 秒\n", c.Guard.TimeoutSeconds, *p.TimeoutSeconds)
	}
	if p.Processing != nil {
		if p.Processing.Enabled {
			b.WriteString("自动处理将自动回复获准群内的真人提问，直接发回原话题，无需逐条确认。\n")
		}
		target, _ := json.Marshal(p.Processing)
		fmt.Fprintf(&b, "替换处理目标 %s\n", target)
	}
	for _, g := range p.Groups {
		i := slices.IndexFunc(c.Feishu.AllowedGroups, func(v config.GroupEntry) bool { return v.ID == g.ID })
		action := "停用"
		if g.Enabled {
			action = "启用"
		}
		fmt.Fprintf(&b, "%s群 %q (%q)\n", action, c.Feishu.AllowedGroups[i].Name, g.ID)
	}
	for _, id := range p.Remove {
		i := slices.IndexFunc(c.Feishu.Colleagues, func(v config.Colleague) bool { return v.ID == id })
		fmt.Fprintf(&b, "删除成员 %q (%q)\n", c.Feishu.Colleagues[i].Name, id)
	}
	for _, m := range p.Members {
		action := "新增"
		if m.ID != "" {
			action = "整条替换"
		}
		data, _ := json.Marshal(m)
		fmt.Fprintf(&b, "%s成员 %s\n", action, data)
	}
	if p.Prompt != nil {
		fmt.Fprintf(&b, "替换提示词 %q", *p.Prompt)
	}
	return b.String()
}
