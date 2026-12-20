package runner

import (
	"context"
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

// T3CodeRunner 通过本机实例的原生 MCP 工具读取目录并提交消息。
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
	if client.token != "" {
		health.ExecutionBlocked = ""
		for _, name := range []string{"t3_thread_launch", "t3_thread_send", "t3_thread_read", "t3_thread_wait"} {
			if !client.tools[name] {
				health.ExecutionBlocked = "T3 未提供完整会话工具，请检查授权"
				break
			}
		}
	}
	health.ProtocolVersion = version
	health.ServerVersion = serverVersion
	return health
}

// connect 每次操作独占 MCP 会话，避免并发消息共享请求编号和取消信号。
func (r *T3CodeRunner) connect(ctx context.Context) (*mcpClient, error) {
	if r.opts.BearerToken == "" {
		return nil, ErrReadOnlyUnavailable
	}
	state, err := discover(r.opts)
	if err != nil {
		return nil, err
	}
	c := newMCPClient(state.Origin, r.opts.BearerToken)
	if _, _, err = c.initialize(ctx); err != nil {
		c.close()
		return nil, err
	}
	return c, nil
}
