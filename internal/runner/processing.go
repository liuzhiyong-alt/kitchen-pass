package runner

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// LocalOrigin 复用运行时发现与回环地址检查，将令牌限定到获授权实例。
func LocalOrigin(opts T3Options) (string, error) {
	state, err := discover(opts)
	return state.Origin, err
}

// RenderPrompt 单次替换变量，不把消息中的模板符号递归解释为指令。
func RenderPrompt(template, message, sender, group, topic, history, when string) string {
	if !strings.Contains(template, "{{message}}") {
		if strings.TrimSpace(template) == "" {
			return message
		}
		template += "\n\n{{message}}"
	}
	return strings.NewReplacer("{{message}}", message, "{{sender}}", sender, "{{group}}", group, "{{topic}}", topic, "{{history}}", history, "{{time}}", when).Replace(template)
}

// BindingKey 仅标识目标，编辑提示词或停用再启用不会改变已有话题归属。
func BindingKey(app, origin string, p config.Processing) string {
	p.Enabled = false
	p.AutoReplyConfirmed = false
	data, _ := json.Marshal([]any{app, origin, p})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// TargetRequest 根据策略决定新建或续聊，固定会话由 T3 继承模型与工作区。
func TargetRequest(p config.Processing, previous string) TurnRequest {
	req := TurnRequest{ProjectID: p.ProjectID, RuntimeMode: "approval-required"}
	switch p.Strategy {
	case "continue", "fresh":
		req.ThreadID, req.FreshContext, req.RuntimeMode = p.ThreadID, p.Strategy == "fresh", p.RuntimeMode
	case "topic", "new":
		if p.Strategy == "topic" {
			req.ThreadID = previous
		}
		req.Workspace, req.Worktree, req.Provider, req.Model = p.Workspace, p.Worktree, p.Provider, p.Model
	}
	return req
}

// Origin 返回当前适配器实际使用的本机地址。
func (r *T3CodeRunner) Origin() (string, error) { return LocalOrigin(r.opts) }
