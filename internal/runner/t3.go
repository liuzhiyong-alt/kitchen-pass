package runner

import (
	"context"
	"errors"
	"time"
)

// T3Options 配置本机发现及显式覆盖；BearerToken 必须由调用方通过安全途径提供，不从 runtime 猜测或提取。
type T3Options struct {
	Origin      string
	Port        int
	HomeDir     string
	RuntimePath string
	BearerToken string
}

// T3CodeRunner 当前仅支持 T3 本地 MCP 状态探测。T3 的 MCP read-only 客户端不能启动线程，
// 而可启动线程的模式不保证文件、网络及其他工具的强制只读隔离。
type T3CodeRunner struct {
	opts T3Options
}

var _ AgentRunner = (*T3CodeRunner)(nil)

// NewT3CodeRunner 构造后端，不会访问真实 T3 服务器。
func NewT3CodeRunner(opts T3Options) *T3CodeRunner {
	return &T3CodeRunner{opts: opts}
}

// Name 返回执行后端标识。
func (*T3CodeRunner) Name() string { return "t3-code" }

// HealthCheck 探测本机 runtime 和 MCP 握手。仅列举工具元数据，不调用任何 T3 工具或链接设备。
func (r *T3CodeRunner) HealthCheck(ctx context.Context) RunnerHealth {
	health := RunnerHealth{Name: r.Name(), ExecutionBlocked: ErrReadOnlyUnavailable.Error()}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := ctx.Err(); err != nil {
		health.Error = err.Error()
		return health
	}
	state, err := discover(r.opts)
	if err != nil {
		health.Error = err.Error()
		return health
	}
	health.Origin, health.Port, health.PID = state.Origin, state.Port, state.PID
	client := newMCPClient(state.Origin, r.opts.BearerToken)
	defer client.close()
	version, serverVersion, err := client.initialize(ctx)
	if err == nil {
		err = client.listTools(ctx)
	}
	if err != nil {
		health.Error = err.Error()
		return health
	}
	health.Available = true
	health.ProtocolVersion = version
	health.ServerVersion = serverVersion
	return health
}

// RunTurn 始终 fail closed；不尝试以 approval-required、plan、提示词或 full-access 替代强制隔离。
func (*T3CodeRunner) RunTurn(ctx context.Context, _ TurnRequest) (TurnResponse, error) {
	if err := ctx.Err(); err != nil {
		return TurnResponse{}, errors.Join(ErrReadOnlyUnavailable, err)
	}
	return TurnResponse{}, ErrReadOnlyUnavailable
}
