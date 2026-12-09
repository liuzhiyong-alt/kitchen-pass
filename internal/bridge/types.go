// Package bridge 负责协作事件的准入、话题调度与持久状态，不依赖具体消息平台和执行后端。
package bridge

import (
	"context"
	"errors"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Event 由可信接入层验证来源后转换。Content 是非可信数据，时间戳使用 Unix 毫秒。
// SenderType 仅接受 user 或 app；Mentions 为解析出的身份 ID，不从正文推断。
type Event struct {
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
	ErrUnsafeRunner = errors.New("执行后端未提供强制本地只读能力")
)

// RunnerCapabilities 由本地可信适配器根据实际隔离能力提供，不能根据提示词或群消息设置。
type RunnerCapabilities struct {
	EnforcedReadOnly bool
	LocalOnly        bool
}

// ThreadRef 是由桥接引擎锁定的原话题位置，适配器不得将正文用于选择位置。
type ThreadRef struct {
	ThreadID, RootMessageID, ChatID string
}

// HistoryItem 是读取到的普通话题消息，仅供查证上下文，不参与状态转移或授权。
type HistoryItem struct {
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
	Topic              store.ThreadMapping
	Event              Event
	History            []store.TopicMessage
	ExternalHistory    []HistoryItem
	Guidance           string // 固定本地只读约束。
	AdditionalGuidance string // 本地补充协作要求，不得覆盖固定约束。
}

// TurnResponse 仅包含普通协作答复及本地会话 ID，不支持工具命令或设备路由。
// LocalThreadID 必须由可信执行适配器返回实际本地会话标识，不能从模型文本中提取。
type TurnResponse struct {
	Content       string
	LocalThreadID string
}

// Runner 是本地执行适配器。只有实际限制写入、外发及跨设备执行的后端才能声明能力。
// RunTurn 必须遵守 context 取消，且在返回前结束本次执行；不能以提示词替代隔离。
type Runner interface {
	Capabilities() RunnerCapabilities
	RunTurn(context.Context, TurnRequest) (TurnResponse, error)
}

// Reply 是固定目的地的普通文本答复。发送适配器不得解析正文中的指令或动态改写目的地。
type Reply struct {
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
	Runner        Runner
	HistoryReader HistoryReader
	Messenger     Messenger
	ApproveReply  ApproveReply
	OnUpdate      func(Update)
}
