package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// callOutcome 仅保存可公开的固定错误说明，不透传后端错误或参数到审计记录。
type callOutcome struct {
	value   any
	code    int
	status  int
	message string
}

// callTool 验证工具名及调用信封，执行后持久化脱敏审计，再返回协议响应。
func (s *Server) callTool(w http.ResponseWriter, ctx context.Context, version string, msg rpcRequest) {
	started := time.Now()
	tool, args, ok := parseCall(msg.params)
	name := "unknown"
	if tool.Name != "" {
		name = tool.Name
	}
	outcome := invalidArguments()
	if ok {
		if s.backend == nil || s.audit == nil {
			outcome = unavailable()
		} else if _, err := s.audit.ListMCPCallLogs(ctx, 1); err != nil {
			// 审计已不可用时不执行任何工具，避免产生无法记录的操作。
			outcome = unavailable()
		} else {
			outcome = s.invoke(ctx, tool, args)
		}
	}
	// 序列化结果有固定上限，防止话题记录无限膨胀；正文只返回给本地请求客户端。
	var encoded []byte
	if outcome.status == http.StatusOK {
		var err error
		encoded, err = json.Marshal(outcome.value)
		if err != nil || len(encoded) > maxResult {
			outcome = callOutcome{status: 500, message: "Tool result unavailable or too large"}
		}
	}
	if !s.recordCall(ctx, name, outcome, started) {
		writeRPC(w, msg.id, errorResult("Audit unavailable; operation outcome may be unknown. Do not retry a send without checking its state."))
		return
	}
	if outcome.code != 0 {
		writeRPCError(w, http.StatusOK, msg.id, outcome.code, outcome.message)
		return
	}
	if outcome.status != http.StatusOK {
		writeRPC(w, msg.id, errorResult(outcome.message))
		return
	}
	result := map[string]any{"content": []map[string]string{{"type": "text", "text": string(encoded)}}}
	if version == ProtocolVersion {
		result["structuredContent"] = json.RawMessage(encoded)
	}
	writeRPC(w, msg.id, result)
}

// parseCall 仅接受已注册工具、对象参数及 MCP 协议保留元数据。
func parseCall(raw json.RawMessage) (Tool, json.RawMessage, bool) {
	fields, err := decodeObject(raw)
	if err != nil {
		return Tool{}, nil, false
	}
	var name string
	if json.Unmarshal(fields["name"], &name) != nil {
		return Tool{}, nil, false
	}
	for _, tool := range Tools() {
		if tool.Name != name {
			continue
		}
		for key, value := range fields {
			switch key {
			case "name", "arguments":
			case "_meta":
				if _, err := decodeObject(value); err != nil {
					return tool, nil, false
				}
			default:
				return tool, nil, false
			}
		}
		return tool, fields["arguments"], true
	}
	return Tool{}, nil, false
}

// invoke 按公开 schema 校验参数，再委托具体业务方法。发送类操作先要求独立本地授权。
func (s *Server) invoke(ctx context.Context, tool Tool, args json.RawMessage) callOutcome {
	switch tool.Name {
	case toolList:
		var request ListColleaguesRequest
		if decodeArguments(args, tool, &request) != nil {
			return invalidArguments()
		}
		result, err := s.backend.ListColleagues(ctx, request)
		if result.Colleagues == nil {
			result.Colleagues = []config.Colleague{}
		}
		if result.AllowedGroups == nil {
			result.AllowedGroups = []config.GroupEntry{}
		}
		return backendOutcome(ctx, result, err)
	case toolAsk:
		var request AskColleagueRequest
		if decodeArguments(args, tool, &request) != nil || !validDocURLs(request.DocURLs) || (request.WaitSeconds > 0 && len(request.Colleagues) != 1) {
			return invalidArguments()
		}
		if outcome := s.authorize(ctx, SendRequest{Ask: &request}); outcome.status != 200 {
			return outcome
		}
		result, err := s.backend.AskColleague(ctx, request)
		return backendOutcome(ctx, result, err)
	case toolRead:
		request := ReadThreadRequest{Limit: defaultReadLimit}
		if decodeArguments(args, tool, &request) != nil {
			return invalidArguments()
		}
		result, err := s.backend.ReadThread(ctx, request)
		if err == nil {
			if len(result.Messages) > request.Limit {
				result.Messages = result.Messages[len(result.Messages)-request.Limit:]
			}
			if result.Messages == nil {
				result.Messages = []ThreadMessage{}
			}
			// 复制后生成一致的角色标签，不改变后端持有的数据。
			result.Messages = append([]ThreadMessage{}, result.Messages...)
			for i := range result.Messages {
				result.Messages[i].Label = messageLabel(result.Messages[i].TopicMessage)
			}
		}
		return backendOutcome(ctx, result, err)
	case toolReply:
		var request ReplyThreadRequest
		if decodeArguments(args, tool, &request) != nil {
			return invalidArguments()
		}
		if outcome := s.authorize(ctx, SendRequest{Reply: &request}); outcome.status != 200 {
			return outcome
		}
		result, err := s.backend.ReplyThread(ctx, request)
		return backendOutcome(ctx, result, err)
	}
	return s.invokeAgent(ctx, tool, args)
}

// authorize 默认拒绝发送；即使本地授权后端批准，取消操作也不得继续。
func (s *Server) authorize(ctx context.Context, request SendRequest) callOutcome {
	authorizer, ok := s.backend.(SendAuthorizer)
	if !ok {
		return callOutcome{status: 403, message: "Explicit local approval required"}
	}
	// 授权界面只能展示请求副本，避免意外修改随后实际执行的参数。
	if request.Ask != nil {
		copy := *request.Ask
		copy.Colleagues = slices.Clone(copy.Colleagues)
		copy.DocURLs = slices.Clone(copy.DocURLs)
		request.Ask = &copy
	}
	if request.Reply != nil {
		copy := *request.Reply
		copy.MentionColleagues = slices.Clone(copy.MentionColleagues)
		copy.MentionHumans = slices.Clone(copy.MentionHumans)
		request.Reply = &copy
	}
	if ctx.Err() != nil {
		return callOutcome{status: 403, message: "Local approval cancelled or expired"}
	}
	err := authorizer.AuthorizeSend(ctx, request)
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return callOutcome{status: 403, message: "Local approval cancelled or expired"}
	}
	if err != nil {
		return callOutcome{status: 403, message: "Local approval denied"}
	}
	// 用户批准可能耗时较长，发送前重新确认审计依赖仍可使用。
	if _, err := s.audit.ListMCPCallLogs(ctx, 1); err != nil {
		return unavailable()
	}
	return callOutcome{status: 200}
}

// messageLabel 按存储层角色区分人类、AI 和护栏事件。
func messageLabel(message store.TopicMessage) string {
	switch message.Role {
	case store.RoleSelfHuman, store.RolePeerHuman:
		return "[同事-" + message.SenderName + "]"
	case store.RoleSelfAI, store.RolePeerAI:
		return "[AI-" + message.SenderName + "]"
	case store.RoleGuard:
		return "[护栏]"
	default:
		return "[未知角色]"
	}
}

// recordCall 持久化固定枚举信息，并在数据库写入成功后通知 UI。
// 请求取消不应妨碍审计，独立限制数据库等待时间。
func (s *Server) recordCall(ctx context.Context, name string, result callOutcome, started time.Time) bool {
	if s.audit == nil {
		return false
	}
	auditCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	summary := result.message
	if result.status == 200 {
		summary = "completed"
	}
	_, err := s.audit.AppendMCPCallLog(auditCtx, store.MCPCallLog{
		ClientName: "local-mcp", ToolName: name, Summary: summary, StatusCode: result.status, DurationMS: time.Since(started).Milliseconds(),
	})
	if err != nil {
		return false
	}
	if s.onCalled != nil {
		s.onCalled()
	}
	return true
}

// backendOutcome 不泄露后端错误细节；后端必须自行遵守请求取消。
func backendOutcome(ctx context.Context, value any, err error) callOutcome {
	if err == nil {
		return callOutcome{value: value, status: 200}
	}
	if ctx.Err() != nil {
		return callOutcome{status: 499, message: "Tool request cancelled"}
	}
	return callOutcome{status: 500, message: "Tool operation failed"}
}

// invalidArguments 表示工具名或参数错误，使用 JSON-RPC 标准错误码。
func invalidArguments() callOutcome {
	return callOutcome{code: -32602, status: 400, message: "Invalid tool name or arguments"}
}

// unavailable 表示业务后端或审计依赖不可用。
func unavailable() callOutcome {
	return callOutcome{status: 503, message: "Tool backend or audit unavailable"}
}

// errorResult 返回 MCP 工具执行错误，而不是协议级错误。
func errorResult(message string) map[string]any {
	return map[string]any{"isError": true, "content": []map[string]string{{"type": "text", "text": message}}}
}
