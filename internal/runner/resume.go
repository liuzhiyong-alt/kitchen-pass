package runner

import (
	"context"
	"errors"
	"time"
)

// ResumeTurn 重新连接只读取已记录的轮次。恢复路径不调用 launch、send 或审批工具。
func (r *T3CodeRunner) ResumeTurn(ctx context.Context, req TurnRequest, runID string) (TurnResponse, error) {
	result := TurnResponse{ThreadID: req.ThreadID, RunID: runID}
	if req.ProjectID == "" || req.ThreadID == "" || runID == "" {
		return result, errors.New("缺少原 T3 会话或运行编号")
	}
	c, err := r.connect(ctx)
	if err != nil {
		return result, err
	}
	defer c.close()
	if err = c.checkThread(ctx, req, true); err != nil {
		return result, err
	}
	result.Content, err = c.awaitReply(ctx, result, req)
	return result, err
}

// awaitReply 保留同一等待者，审批期间只读原轮。由调用方的超时或暂停结束等待。
func (c *mcpClient) awaitReply(ctx context.Context, result TurnResponse, req TurnRequest) (string, error) {
	args := map[string]any{"threadId": result.ThreadID, "runId": result.RunID, "timeoutMs": 2000}
	waiting := false
	if req.Progress != nil {
		if err := req.Progress(result, false); err != nil {
			return "", err
		}
	}
	for {
		var wait struct {
			ThreadID, RunID, Status       string
			TimedOut, HasPendingChildRuns bool
		}
		if err := c.tool(ctx, "t3_thread_wait", args, &wait); err != nil {
			return "", err
		}
		if wait.ThreadID != result.ThreadID || wait.RunID != result.RunID {
			return "", errors.New("T3 返回的执行轮次不匹配")
		}
		pending := wait.Status == "waiting"
		switch wait.Status {
		case "running":
			// 0.1.16 在命令待审批时仍可能返回 running。排队中的其他轮次不得冒领审批。
			if wait.TimedOut {
				var data struct{ Thread threadInfo }
				if err := c.tool(ctx, "t3_thread_read", map[string]any{"threadId": result.ThreadID, "limit": 1, "maxCharsPerItem": 1}, &data); err != nil {
					return "", err
				}
				if data.Thread.ThreadID != result.ThreadID {
					return "", errors.New("T3 返回了其他会话")
				}
				pending = data.Thread.ActiveRunID == result.RunID && data.Thread.PendingRequestCount > 0
			}
		case "waiting", "queued", "starting", "preparing", "completed":
		default:
			return "", errors.New("T3 任务失败或已停止，请在目标会话查看详情")
		}
		if pending != waiting {
			waiting = pending
			if req.Progress != nil {
				if err := req.Progress(result, waiting); err != nil {
					return "", err
				}
			}
		}
		if wait.Status == "completed" {
			// 不能把派单进度误发为最终回复，也不能冒领其他轮次的结果。
			if wait.HasPendingChildRuns {
				return "", errors.New("主控仍有子任务，已停止发送进度。需要独立接手时请使用话题移交")
			}
			if req.ThreadID != "" && req.Progress != nil {
				if err := c.checkThread(ctx, req, true); err != nil {
					return "", err
				}
			}
			return c.reply(ctx, result)
		}
		// 显式 waiting 可能立即返回，限制轮询频率并允许即时取消。
		delay := 100 * time.Millisecond
		if pending {
			delay = time.Second
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(delay):
		}
	}
}
