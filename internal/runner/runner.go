// Package runner 提供协作引擎的执行接口及 T3 本地状态探测。
package runner

import (
	"context"
	"errors"
)

// ErrReadOnlyUnavailable 表示缺少 T3 授权或必填执行参数。
var ErrReadOnlyUnavailable = errors.New("请先完成 T3 授权和消息处理配置")

// AgentRunner 是协作引擎的执行接缝。执行权限由目标 T3 实例裁决。
type AgentRunner interface {
	Name() string
	HealthCheck(ctx context.Context) RunnerHealth
	RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error)
}

// RunnerHealth 区分协议连通性与工具可用性，实际执行权限由 T3 裁决；LinkedEnvironments 为 nil 表示未探测。
type RunnerHealth struct {
	Name               string `json:"name"`
	Available          bool   `json:"available"`
	ReadOnlyAvailable  bool   `json:"read_only_available"`
	Origin             string `json:"origin,omitempty"`
	Port               int    `json:"port,omitempty"`
	PID                int    `json:"pid,omitempty"`
	ServerVersion      string `json:"server_version,omitempty"`
	ProtocolVersion    string `json:"protocol_version,omitempty"`
	LinkedEnvironments *int   `json:"linked_environments"`
	Error              string `json:"error,omitempty"`
	ExecutionBlocked   string `json:"execution_blocked,omitempty"`
}

// TurnRequest 仅发送渲染后的 Prompt，SystemPrompt 保留用于旧接口兼容。
type TurnRequest struct {
	Images [][]byte
	// Progress 只在取得执行编号或审批状态发生变化时同步调用。
	Progress                                        func(TurnResponse, bool) error
	ProjectID, Workspace, Worktree, Provider, Model string
	InheritFrom                                     string
	RequestID, RuntimeMode                          string
	FreshContext                                    bool
	ThreadID                                        string
	FeishuThreadID                                  string
	Title                                           string
	Prompt                                          string
	SystemPrompt                                    string
}

// TurnResponse 保存受约束后端返回的线程标识和回复内容。
type TurnResponse struct {
	RunID    string
	ThreadID string
	Content  string
}
