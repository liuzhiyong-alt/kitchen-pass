package gui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Agent 将 MCP 限定到桌面业务方法，原生确认能力只能由启动入口注入。
type Agent struct {
	*API
	Confirm      func(context.Context, string) bool
	ClientForApp func(string) (*feishu.Client, error)
}

// agentMembers 将旧数据中缺省的别名转为协议要求的数组，便于原样回填。
func agentMembers(members []config.Colleague) []config.Colleague {
	out := slices.Clone(members)
	for i := range out {
		if out[i].Aliases == nil {
			out[i].Aliases = []string{}
		}
	}
	return out
}

// AgentStatus 只投影协作设置和连接事实，排除探测详情、凭证和本机信任。
func (a Agent) AgentStatus() any {
	c, h := a.Config.Snapshot(), a.health()
	return map[string]any{
		"offline": a.Ops.Offline, "feishu_connected": h.FeishuConnected,
		"t3_ready": h.T3Ready, "t3_connected": h.T3Connected,
		"mode": c.Mode, "listening": c.Listening, "processing": c.Processing,
		"guard": map[string]any{
			"max_bot_turns": c.Guard.MaxBotTurns, "timeout_seconds": c.Guard.TimeoutSeconds,
			"has_prompt": c.Guard.SystemPrompt != "",
		},
		"pending": h.Pending, "active": h.Active,
		"groups": c.Feishu.AllowedGroups, "members": agentMembers(c.Feishu.Colleagues),
	}
}

// AgentCatalog 通过已配置的本机 T3 连接查询目录。
func (a Agent) AgentCatalog(ctx context.Context, project string) (any, error) {
	if a.Ops.Offline || a.Ops.T3 == nil {
		return nil, errors.New("T3 不可用")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return a.Ops.T3().Catalog(ctx, project)
}

// enabledGroup 限制成员查询和话题访问到启用的协作群。
func enabledGroup(c config.Config, id string) bool {
	return slices.ContainsFunc(c.Feishu.AllowedGroups, func(g config.GroupEntry) bool { return g.ID == id && g.Enabled })
}

// AgentMembers 仅查询当前应用有权读取的群，不同步或更改团队映射。
func (a Agent) AgentMembers(ctx context.Context, chat, name string) (any, error) {
	members, err := a.groupMembers(ctx, a.Config.Secrets().AppID, chat)
	if err != nil {
		return nil, err
	}
	if name != "" {
		members = slices.DeleteFunc(members, func(m feishu.Member) bool { return m.Name != name })
	}
	return map[string]any{"chat_id": chat, "members": members, "count": len(members)}, nil
}

// groupMembers 查询与导入共用应用和启用群校验，必须成功读取完整名单。
func (a Agent) groupMembers(ctx context.Context, app, chat string) ([]feishu.Member, error) {
	if app == "" || a.Ops.Offline || a.ClientForApp == nil || !enabledGroup(a.Config.Snapshot(), chat) {
		return nil, errors.New("群不可用")
	}
	client, err := a.ClientForApp(app)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return client.ListMembers(ctx, chat)
}

// AgentTopics 排除消息正文和执行内部状态，以运行中任务覆盖持久化等待状态。
func (a Agent) AgentTopics(ctx context.Context, id string) (any, error) {
	var topics []store.ThreadMapping
	var err error
	if id == "" {
		topics, err = a.Store.ListThreads(ctx, store.TopicFilter{})
	} else {
		var t store.ThreadMapping
		t, err = a.Store.GetThread(ctx, id)
		topics = []store.ThreadMapping{t}
	}
	if err != nil {
		return nil, err
	}
	a.projectTopicStates(topics)
	cfg := a.Config.Snapshot()
	result := []map[string]any{}
	for _, t := range topics {
		if !enabledGroup(cfg, t.ChatID) {
			continue
		}
		result = append(result, map[string]any{"thread_id": t.FeishuThreadID, "chat_id": t.ChatID, "title": t.TopicTitle, "status": t.Status, "consecutive_bot_turns": t.ConsecutiveBotTurns, "updated_at": t.UpdatedAt})
	}
	return map[string]any{"topics": result}, nil
}

// approved 请求原生确认，禁止无界面模式或等待期间取消的请求写入。
func (a Agent) approved(ctx context.Context, notice string) bool {
	return ctx.Err() == nil && a.Confirm != nil && a.Confirm(ctx, notice) && ctx.Err() == nil
}

// AgentControl 按明确的目标状态调用引擎，避免重试时反转开关或解开已升级话题。
func (a Agent) AgentControl(ctx context.Context, id, action string) (any, error) {
	t, err := a.Store.GetThread(ctx, id)
	if err != nil || !enabledGroup(a.Config.Snapshot(), t.ChatID) {
		return nil, errors.New("话题不可用")
	}
	op, value := a.Ops.SetPaused, true
	switch action {
	case "pause":
		if t.Status != store.StatusActive && t.Status != store.StatusT3Waiting {
			return nil, errors.New("不可暂停")
		}
	case "resume":
		if t.Status != store.StatusPaused {
			return nil, errors.New("仅可恢复暂停的话题")
		}
		value = false
	case "done":
		op = a.Ops.SetDone
	case "reopen":
		if t.Status != store.StatusDone {
			return nil, errors.New("仅可重新打开已完成话题")
		}
		op, value = a.Ops.SetDone, false
	default:
		return nil, errors.New("未知操作")
	}
	if op == nil {
		return nil, errors.New("引擎不可用")
	}
	notice := fmt.Sprintf("本机 Agent 请求%s话题。请核对群和话题标识。\n群 %q\n话题 %q\n标题（不可信）%q", map[string]string{"pause": "暂停", "resume": "恢复", "done": "完成", "reopen": "重新打开"}[action], t.ChatID, id, t.TopicTitle)
	if !a.approved(ctx, notice) {
		return nil, mcpserver.ErrAgentDenied
	}
	// 确认期间可能已被其他窗口处理，禁止覆盖新状态。
	now, err := a.Store.GetThread(ctx, id)
	if err != nil || now != t || !enabledGroup(a.Config.Snapshot(), now.ChatID) {
		return nil, errors.New("话题状态已变化")
	}
	if err = op(ctx, id, value); err != nil {
		return nil, err
	}
	a.Events.Publish("topic.updated")
	return a.AgentTopics(ctx, id)
}
