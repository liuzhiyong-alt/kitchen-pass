package store

import (
	"database/sql"
	"time"
)

const (
	StatusT3Waiting = "t3_waiting"
	StatusActive    = "active"
	StatusEscalated = "escalated"
	StatusPaused    = "paused"
	StatusDone      = "done"
	StatusError     = "error"
	RoleSelfHuman   = "self-human"
	RolePeerHuman   = "peer-human"
	RoleSelfAI      = "self-ai"
	RolePeerAI      = "peer-ai"
	RoleGuard       = "guard"
)

// ErrNotFound 是找不到指定话题或消息时的错误。
var ErrNotFound = sql.ErrNoRows

// ThreadMapping 对应飞书话题、本地 T3 Thread 和防失控状态。
// 所有时间字段使用 Unix 毫秒时间戳。
type ThreadMapping struct {
	FeishuThreadID      string `json:"feishu_thread_id"`
	ChatID              string `json:"chat_id"`
	ChatName            string `json:"chat_name"`
	RootMessageID       string `json:"root_message_id"`
	TopicTitle          string `json:"topic_title"`
	ParticipantsSummary string `json:"participants_summary"`
	T3Pending           string `json:"-"`
	T3Binding           string `json:"-"`
	T3RunID             string `json:"t3_run_id,omitempty"`
	T3ThreadID          string `json:"t3_thread_id"`
	ConsecutiveBotTurns int    `json:"consecutive_bot_turns"`
	LastDurationMS      int64  `json:"last_duration_ms"`
	Status              string `json:"status"`
	CreatedAt           int64  `json:"created_at"`
	UpdatedAt           int64  `json:"updated_at"`
}

// TopicFilter 对应话题列表 API 的筛选与排序选项。
type TopicFilter struct {
	Status string
	Group  string
	Q      string
	Sort   string
	Dir    string
}

// ProcessedMessage 是用于原子去重的飞书消息标识。
type ProcessedMessage struct {
	Pending        string `json:"-"`
	MessageID      string `json:"message_id"`
	FeishuThreadID string `json:"feishu_thread_id"`
	SenderType     string `json:"sender_type"`
	SenderID       string `json:"sender_id"`
	ProcessedAt    int64  `json:"processed_at"`
}

// TopicMessage 保存话题中四方角色及护栏消息的正文摘要。
type TopicMessage struct {
	ID             int64  `json:"id"`
	FeishuThreadID string `json:"feishu_thread_id"`
	FeishuMsgID    string `json:"feishu_msg_id"`
	Role           string `json:"role"`
	SenderName     string `json:"sender_name"`
	Content        string `json:"content"`
	CreatedAt      int64  `json:"created_at"`
}

// MCPCallLog 保存一次本地 MCP 工具调用的审计记录。
type MCPCallLog struct {
	ID         int64  `json:"id"`
	ClientName string `json:"client_name"`
	ToolName   string `json:"tool_name"`
	Summary    string `json:"summary"`
	StatusCode int    `json:"status_code"`
	DurationMS int64  `json:"duration_ms"`
	CreatedAt  int64  `json:"created_at"`
}

// timestamp 为零值自动补充当前时间，其余值保持原样。
func timestamp(value int64) int64 {
	if value == 0 {
		return time.Now().UnixMilli()
	}
	return value
}

// validStatus 判断话题状态是否属于文档定义的状态集合。
func validStatus(status string) bool {
	switch status {
	case StatusT3Waiting, StatusActive, StatusEscalated, StatusPaused, StatusDone, StatusError:
		return true
	}
	return false
}

// validRole 判断消息角色是否合法。
func validRole(role string) bool {
	switch role {
	case RoleSelfHuman, RolePeerHuman, RoleSelfAI, RolePeerAI, RoleGuard:
		return true
	}
	return false
}
