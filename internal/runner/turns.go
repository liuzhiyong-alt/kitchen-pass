package runner

import (
	"context"
	"errors"
	"strings"
)

// ErrApprovalRequired 表示会话等待 T3 用户处理，不能代答或另投会话。
var ErrApprovalRequired = errors.New("请在 T3 中处理待审批或待回答的请求")

// RunTurn 使用应用提供的稳定请求标识去重。取消等待不会中断共享会话的其他任务。
func (r *T3CodeRunner) RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error) {
	var result TurnResponse
	if req.ProjectID == "" || req.RequestID == "" || strings.TrimSpace(req.Prompt) == "" {
		return result, ErrReadOnlyUnavailable
	}
	c, err := r.connect(ctx)
	if err != nil {
		return result, err
	}
	defer c.close()
	var project projectInfo
	if err = c.tool(ctx, "t3_project_read", map[string]any{"projectId": req.ProjectID}, &project); err != nil {
		return result, err
	}
	if project.ID != req.ProjectID || project.ArchivedAt != "" || project.DeletedAt != "" {
		return result, errors.New("目标 T3 项目已失效")
	}
	args := map[string]any{"message": req.Prompt, "clientRequestId": req.RequestID}
	name := "t3_thread_launch"
	if req.ThreadID == "" {
		// 移交仅继承已核验主控的模型，不继承工作树或扩大权限。
		if req.InheritFrom != "" {
			source := req
			source.ThreadID = req.InheritFrom
			t, err := c.readTarget(ctx, source)
			if err != nil {
				return result, err
			}
			req.Provider, req.Model = t.ProviderInstanceID, t.Model
		}
		if err := addLaunch(args, req); err != nil {
			return result, err
		}
	} else {
		if err := c.checkThread(ctx, req, false); err != nil {
			return result, err
		}
		name = "t3_thread_send"
		args["threadId"], args["mode"], args["freshContext"] = req.ThreadID, "queue", req.FreshContext
	}
	if len(req.Images) > 0 {
		err = c.sendImages(ctx, req, args, &result)
	} else {
		err = c.tool(ctx, name, args, &result)
	}
	if err != nil {
		return TurnResponse{}, err
	}
	if result.ThreadID == "" || result.RunID == "" || (req.ThreadID != "" && req.ThreadID != result.ThreadID) {
		return TurnResponse{}, errors.New("T3 未返回匹配的执行轮次")
	}
	result.Content, err = c.awaitReply(ctx, result, req)
	return result, err
}

// addLaunch 显式设置新会话权限，避免继承客户端的高权限默认值。
func addLaunch(args map[string]any, req TurnRequest) error {
	mode := req.RuntimeMode
	if mode == "" {
		mode = "approval-required"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "Kitchen Pass"
	}
	args["title"], args["projectId"], args["runtimeMode"] = title, req.ProjectID, mode
	if req.Provider != "" || req.Model != "" {
		if req.Provider == "" || req.Model == "" {
			return errors.New("请选择完整的 T3 模型和提供商")
		}
		args["modelSelection"] = map[string]string{"instanceId": req.Provider, "model": req.Model}
	}
	strategy := map[string]any{"type": req.Workspace}
	switch req.Workspace {
	case "", "root":
		strategy["type"] = "root"
	case "worktree", "existing_worktree":
		if strings.TrimSpace(req.Worktree) == "" {
			return errors.New("请选择工作副本或填写基线分支")
		}
		if req.Workspace == "worktree" {
			strategy["baseRef"] = req.Worktree
			strategy["startFromOrigin"] = false
		} else {
			strategy["worktreePath"] = req.Worktree
		}
	default:
		return errors.New("未知 T3 工作区类型")
	}
	args["workspaceStrategy"] = strategy
	return nil
}

// checkThread 发送前复核会话归属和原生权限，禁止向已失效的目标或待回答会话追加提问。
func (c *mcpClient) checkThread(ctx context.Context, req TurnRequest, reading bool) error {
	t, err := c.readTarget(ctx, req)
	if err != nil {
		return err
	}
	if !reading && t.PendingRequestCount > 0 {
		return ErrApprovalRequired
	}
	return nil
}

// readTarget 只允许使用本项目仍可写且权限未变的独立会话。
func (c *mcpClient) readTarget(ctx context.Context, req TurnRequest) (threadInfo, error) {
	var data struct{ Thread threadInfo }
	if err := c.tool(ctx, "t3_thread_read", map[string]any{"threadId": req.ThreadID, "limit": 1, "maxCharsPerItem": 1}, &data); err != nil {
		return threadInfo{}, err
	}
	t := data.Thread
	if t.ThreadID != req.ThreadID || t.ProjectID != req.ProjectID || t.Archived || t.ReadOnly || t.ParentThreadID != "" {
		return threadInfo{}, errors.New("目标 T3 会话已失效，请重新绑定")
	}
	expected := req.RuntimeMode
	// 按话题复用的新会话从 Supervised 开始，权限变化后须重新绑定。
	if expected == "" {
		expected = "approval-required"
	}
	if t.RuntimeMode != expected {
		return threadInfo{}, errors.New("T3 会话权限已变更，请重新绑定")
	}
	return t, nil
}

// replyItem 对应 T3 消息时间线的一段文本，分页截断时禁止发送不完整内容。
type replyItem struct {
	Type, RunID, SourceThreadID, Text, ItemID string
	TextTruncated                             bool
	NextTextOffset                            *int
}

// reply 从最近一页向前检索，只采纳目标轮次的最终助手消息。
func (c *mcpClient) reply(ctx context.Context, result TurnResponse) (string, error) {
	args := map[string]any{"threadId": result.ThreadID, "view": "messages", "limit": 100, "maxCharsPerItem": 20000}
	for {
		var page struct {
			Items           []replyItem
			EarlierPosition *int
		}
		if err := c.tool(ctx, "t3_thread_read", args, &page); err != nil {
			return "", err
		}
		for i := len(page.Items) - 1; i >= 0; i-- {
			item := page.Items[i]
			if item.RunID != result.RunID || item.Type != "assistant_message" || item.SourceThreadID != result.ThreadID {
				continue
			}
			if strings.TrimSpace(item.Text) == "" {
				break
			}
			return c.fullText(ctx, result, item)
		}
		if page.EarlierPosition == nil || *page.EarlierPosition <= 0 {
			break
		}
		if old, ok := args["beforePosition"].(int); ok && old <= *page.EarlierPosition {
			break
		}
		args["beforePosition"] = *page.EarlierPosition
	}
	return "", errors.New("T3 未返回本轮助手回复")
}

// fullText 继续读取被 T3 截断的同一条消息，限制累积大小。
func (c *mcpClient) fullText(ctx context.Context, result TurnResponse, item replyItem) (string, error) {
	var body strings.Builder
	body.WriteString(item.Text)
	offset := 0
	for item.TextTruncated {
		if item.NextTextOffset == nil || *item.NextTextOffset <= offset || body.Len() >= maxResponseBytes {
			return "", errors.New("T3 回复过长或分页无效")
		}
		offset = *item.NextTextOffset
		var more struct{ Items []replyItem }
		args := map[string]any{"threadId": result.ThreadID, "itemId": item.ItemID, "textOffset": offset, "maxCharsPerItem": 20000}
		if err := c.tool(ctx, "t3_thread_read", args, &more); err != nil {
			return "", err
		}
		if len(more.Items) != 1 || more.Items[0].ItemID != item.ItemID || more.Items[0].RunID != result.RunID || more.Items[0].SourceThreadID != result.ThreadID {
			return "", errors.New("T3 回复分页不匹配")
		}
		item = more.Items[0]
		body.WriteString(item.Text)
	}
	return body.String(), nil
}
