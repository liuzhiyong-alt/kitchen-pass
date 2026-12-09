package store

import (
	"context"
	"fmt"
)

// AppendMCPCallLog 写入 MCP 工具调用审计记录，返回自增 ID。
func (s *Store) AppendMCPCallLog(ctx context.Context, log MCPCallLog) (int64, error) {
	if log.ToolName == "" || log.DurationMS < 0 {
		return 0, fmt.Errorf("无效的工具名称或调用耗时")
	}
	if log.ClientName == "" {
		log.ClientName = "t3-code"
	}
	result, err := s.db.ExecContext(ctx, "INSERT INTO mcp_call_logs(client_name,tool_name,summary,status_code,duration_ms,created_at) VALUES(?,?,?,?,?,?)", log.ClientName, log.ToolName, log.Summary, log.StatusCode, log.DurationMS, timestamp(log.CreatedAt))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// ListMCPCallLogs 按创建时间倒序返回最近调用，limit=0 默认返回 50 条。
func (s *Store) ListMCPCallLogs(ctx context.Context, limit int) ([]MCPCallLog, error) {
	if limit < 0 {
		return nil, fmt.Errorf("调用数量限制不能为负数")
	}
	if limit == 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,client_name,tool_name,summary,status_code,duration_ms,created_at FROM mcp_call_logs ORDER BY created_at DESC, id DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logs := []MCPCallLog{}
	for rows.Next() {
		var log MCPCallLog
		if err := rows.Scan(&log.ID, &log.ClientName, &log.ToolName, &log.Summary, &log.StatusCode, &log.DurationMS, &log.CreatedAt); err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}
