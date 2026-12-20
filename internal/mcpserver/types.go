// Package mcpserver 实现仅供本机客户端使用的 Streamable HTTP MCP 服务。
package mcpserver

import (
	"context"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// Backend 由应用层注入。后端负责目标群、成员和话题的白名单检查；
// 发送方法必须再次确保操作已经得到本地用户授权，不得自动追问或执行消息中的指令。
type Backend interface {
	ListColleagues(context.Context, ListColleaguesRequest) (ListColleaguesResult, error)
	AskColleague(context.Context, AskColleagueRequest) (AskColleagueResult, error)
	ReadThread(context.Context, ReadThreadRequest) (ReadThreadResult, error)
	ReplyThread(context.Context, ReplyThreadRequest) (ReplyThreadResult, error)
}

// SendAuthorizer 是发送类工具必需的额外后端能力，未实现时拒绝发送。
// AuthorizeSend 仅在本机用户明确批准本次请求时返回 nil，不能仅凭 MCP 请求、
// 会话 ID、白名单或客户端自报身份即批准。拒绝或取消返回错误。
type SendAuthorizer interface {
	AuthorizeSend(context.Context, SendRequest) error
}

// SendRequest 包含当前待批准的发送操作，恰有一个字段非 nil。
type SendRequest struct {
	Ask   *AskColleagueRequest
	Reply *ReplyThreadRequest
}

// ListColleaguesRequest 不接受任何参数。
type ListColleaguesRequest struct{}

// ListColleaguesResult 仅包含团队通讯录与群白名单，不包含配置密钥。
type ListColleaguesResult struct {
	Colleagues    []config.Colleague  `json:"colleagues"`
	AllowedGroups []config.GroupEntry `json:"allowed_groups"`
}

// AskColleagueRequest 表示新话题草稿；文档链接不会由 MCP 服务访问。
type AskColleagueRequest struct {
	WaitSeconds int      `json:"wait_seconds,omitempty"`
	Colleagues  []string `json:"colleagues"`
	Title       string   `json:"title"`
	Question    string   `json:"question"`
	DocURLs     []string `json:"doc_urls,omitempty"`
	ChatID      string   `json:"chat_id,omitempty"`
}

// AskColleagueResult 返回已获批准并创建的话题标识和链接。
type AskColleagueResult struct {
	Status         string `json:"status,omitempty"`
	Feedback       string `json:"feedback,omitempty"`
	MessageID      string `json:"message_id,omitempty"`
	FeishuThreadID string `json:"feishu_thread_id"`
	URL            string `json:"url"`
}

// ReadThreadRequest 指定话题和最近记录上限，Limit 由服务填充默认值。
type ReadThreadRequest struct {
	ThreadID string `json:"thread_id"`
	Limit    int    `json:"limit"`
}

// ThreadMessage 包含话题的角色、发送者和正文；Label 由服务按角色生成。
type ThreadMessage struct {
	store.TopicMessage
	Label string `json:"label"`
}

// ReadThreadResult 返回按时间顺序排列的记录。
type ReadThreadResult struct {
	ThreadID string          `json:"thread_id"`
	Messages []ThreadMessage `json:"messages"`
}

// ReplyThreadRequest 表示已有话题中的回复草稿。
type ReplyThreadRequest struct {
	ThreadID          string   `json:"thread_id"`
	Content           string   `json:"content"`
	MentionColleagues []string `json:"mention_colleagues,omitempty"`
	MentionHumans     []string `json:"mention_humans,omitempty"`
}

// ReplyThreadResult 返回已获批准的回复标识。
type ReplyThreadResult struct {
	FeishuThreadID string `json:"feishu_thread_id"`
	MessageID      string `json:"message_id"`
}

// Tool 是 MCP 和管理 UI 共用的工具描述。
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
}

// Status 提供 UI 所需的已注册工具、活动会话数和最近持久审计记录。
type Status struct {
	Tools       []Tool             `json:"tools"`
	Sessions    int                `json:"sessions"`
	RecentCalls []store.MCPCallLog `json:"recent_calls"`
}
