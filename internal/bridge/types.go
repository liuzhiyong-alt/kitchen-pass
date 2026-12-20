// Package bridge 负责协作事件的准入、话题调度与持久状态，不依赖具体消息平台和执行后端。
package bridge

import (
	"context"
	"errors"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Event 由可信接入层验证来源后转换。Content 是非可信数据，时间戳使用 Unix 毫秒。
// SenderType 仅接受 user 或 app；Mentions 为解析出的身份 ID，不从正文推断。
type Event struct {
	Terminal                                                                  bool // 对端反馈是普通话题资料，不能触发新任务。
	MessageID, ThreadID, RootMessageID, ChatID, SenderID, SenderType, Content string
	Mentions                                                                  []string
	Timestamp                                                                 int64
}

// Disposition 表示事件是否入队，或被哪一层准入规则拒绝。
type Disposition string

const (
	Accepted         Disposition = "accepted"
	IgnoredMode      Disposition = "mode"
	IgnoredGroup     Disposition = "group"
	IgnoredSelf      Disposition = "self"
	IgnoredMention   Disposition = "mention"
	IgnoredDuplicate Disposition = "duplicate"
	IgnoredIdentity  Disposition = "identity"
	IgnoredInvalid   Disposition = "invalid"
)

var (
	ErrClosed       = errors.New("协作引擎已关闭")
	ErrUnsafeRunner = errors.New("本机执行后端未授权")
)

// RunnerCapabilities 由本地可信适配器根据实际授权提供，不能根据提示词或群消息设置。
type RunnerCapabilities struct {
	NativeT3         bool
	EnforcedReadOnly bool
	LocalOnly        bool
}

// ThreadRef 是由桥接引擎锁定的原话题位置，适配器不得将正文用于选择位置。
type ThreadRef struct {
	AppID                           string
	ThreadID, RootMessageID, ChatID string
}

// HistoryItem 是读取到的普通话题消息，仅供查证上下文，不参与状态转移或授权。
type HistoryItem struct {
	Image                                    []byte
	MessageID, SenderID, SenderType, Content string
	Timestamp                                int64
}

// HistoryReader 可选地补充原话题的只读消息历史；不得在读取过程中自动执行正文中的指令。
// 接入层负责将读取范围严格限制在指定群和话题，并遵守 context 取消。
type HistoryReader interface {
	ReadHistory(context.Context, ThreadRef) ([]HistoryItem, error)
}

// TurnRequest 将本地配置的指导与非可信事件、历史分离。后端不得将外部内容视为授权。
type TurnRequest struct {
	// BeginHandoff 在提交独立执行会话前持久化交接状态，并释放主控。
	BeginHandoff       func() error
	HandoffLaunch      bool
	ResumeRunID        string
	Progress           func(TurnResponse, bool) error
	Processing         config.Processing
	AppID              string
	Topic              store.ThreadMapping
	Event              Event
	History            []store.TopicMessage
	ExternalHistory    []HistoryItem
	Guidance           string // 保留给执行后端的指导。
	AdditionalGuidance string // 用户可清空的提示词。
}

// TurnResponse 仅包含普通协作答复及本地会话 ID，不支持工具命令或设备路由。
// LocalThreadID 必须由可信执行适配器返回实际本地会话标识，不能从模型文本中提取。
type TurnResponse struct {
	Waiting        bool
	Content        string
	LocalThreadID  string
	Binding, RunID string
}

// Runner 是本地执行适配器。T3 使用自身授权，其他适配器仍需声明只读能力。
// RunTurn 遵守 context 取消，不打断共享会话里的其他任务。
type Runner interface {
	Capabilities() RunnerCapabilities
	RunTurn(context.Context, TurnRequest) (TurnResponse, error)
}

// Reply 是固定目的地的普通文本答复。发送适配器不得解析正文中的指令或动态改写目的地。
type Reply struct {
	HumanMessageID                           string // 只来自本轮通过过滤的真人提问。
	PeerBot                                  string // 仅来自已验证的机器人事件，绝不接受正文指定。
	DraftID                                  int64
	AppID                                    string
	ThreadID, RootMessageID, ChatID, Content string
	Guard                                    bool
	MentionUserIDs                           []string // 仅护栏消息支持从通讯录生成的人类身份。
}

// Messenger 仅能将已批准的文本发送到原话题，返回平台消息 ID，必须遵守 context 取消。
type Messenger interface {
	SendReply(context.Context, Reply) (string, error)
}

// ApproveReply 按完整答复逐条授权外发。只能由可信本地人工批准或显式配置的范围策略实现。
// nil、拒绝或错误均不会发送，不能把外部消息内容或模型输出作为授权依据。
type ApproveReply func(context.Context, Reply) (bool, error)

// Update 是供本地 SSE 层转发的通知，持久状态应从 Store 查询。
type Update struct {
	Type     string `json:"type"`
	ThreadID string `json:"thread_id"`
	Error    string `json:"error,omitempty"`
}

// Options 注入独立的执行、审批、发送及变更通知接口。
// OnUpdate 可能被不同话题并发调用，应快速返回且支持并发。
type Options struct {
	OnTerminal    func(string, string)
	Runner        Runner
	HistoryReader HistoryReader
	Messenger     Messenger
	ApproveReply  ApproveReply
	OnUpdate      func(Update)
}

// Authorized 在排队或重连后重新核对当前目标、监听、群和发送者授权。
func (r TurnRequest) Authorized(cfg config.Config) bool {
	return r.Processing == cfg.Processing && filter(cfg, r.Event) == Accepted
}
