package config

import (
	"errors"
	"strings"
)

// Processing 保存单个飞书应用的 T3 目标。提示词沿用 Guard 中的持久字段。
type Processing struct {
	// 省略关闭值，兼容已有会话与队列的绑定摘要。
	Handoff bool `json:"handoff,omitempty"`
	// AutoReplyConfirmed 记录新版自动处理的外发确认，旧配置保持逐条审批。
	AutoReplyConfirmed bool   `json:"auto_reply_confirmed,omitempty"`
	Enabled            bool   `json:"enabled"`
	Strategy           string `json:"strategy"`
	ProjectID          string `json:"project_id"`
	ThreadID           string `json:"thread_id"`
	Workspace          string `json:"workspace"`
	Worktree           string `json:"worktree"`
	Provider           string `json:"provider"`
	Model              string `json:"model"`
	RuntimeMode        string `json:"runtime_mode"`
}

// Fixed 判断新消息是否必须投到用户明确指定的会话。
func (p Processing) Fixed() bool { return p.Strategy == "continue" || p.Strategy == "fresh" }

// Validate 检查可执行目标，禁止缺失固定会话时回退到新建。
func (p Processing) Validate() error {
	if strings.TrimSpace(p.ProjectID) == "" {
		return errors.New("请选择 T3 项目")
	}
	if p.Handoff && (p.Strategy != "continue" || p.RuntimeMode != "approval-required") {
		return errors.New("话题移交只支持在受监督会话中继续对话")
	}
	if p.Fixed() {
		if strings.TrimSpace(p.ThreadID) == "" {
			return errors.New("请选择已有会话")
		}
		return nil
	}
	if (p.Strategy != "topic" && p.Strategy != "new") || p.ThreadID != "" {
		return errors.New("会话策略无效")
	}
	if p.RuntimeMode != "" && p.RuntimeMode != "approval-required" {
		return errors.New("新会话使用 T3 Supervised 权限")
	}
	switch p.Workspace {
	case "root":
	case "worktree", "existing_worktree":
		if strings.TrimSpace(p.Worktree) == "" {
			return errors.New("请选择指定工作副本或填写基线分支")
		}
	default:
		return errors.New("工作区无效")
	}
	if (p.Model == "") != (p.Provider == "") {
		return errors.New("模型和提供商需要一起选择")
	}
	return nil
}
