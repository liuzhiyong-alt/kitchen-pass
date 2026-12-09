// Package runner 提供协作引擎的执行接口及 T3 本地状态探测。
package runner

import (
	"context"
	"errors"
)

// ErrReadOnlyUnavailable 表示后端无法证明执行过程具备强制只读隔离。
var ErrReadOnlyUnavailable = errors.New("执行后端不具备可验证的只读隔离，已拒绝执行")

// AgentRunner 是协作引擎的执行接缝。实现必须在执行前强制约束权限，而非仅依赖提示词。
type AgentRunner interface {
	Name() string
	HealthCheck(ctx context.Context) RunnerHealth
	RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error)
}

// RunnerHealth 区分协议连通性和自动执行权限；LinkedEnvironments 为 nil 表示未探测。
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

// TurnRequest 保存话题关联和待查证内容；SystemPrompt 仅作为上下文，不是权限机制。
type TurnRequest struct {
	ThreadID       string
	FeishuThreadID string
	Title          string
	Prompt         string
	SystemPrompt   string
}

// TurnResponse 保存受约束后端返回的线程标识和回复内容。
type TurnResponse struct {
	ThreadID string
	Content  string
}
