package store

import (
	"context"
	"fmt"
)

// MarkProcessed 原子插入飞书消息标识；首次返回 true，断线重推或并发重复调用返回 false。
func (s *Store) MarkProcessed(ctx context.Context, m ProcessedMessage) (bool, error) {
	if m.MessageID == "" || m.FeishuThreadID == "" || m.SenderID == "" || (m.SenderType != "user" && m.SenderType != "app") {
		return false, fmt.Errorf("无效的去重消息标识或发送者")
	}
	result, err := s.db.ExecContext(ctx, "INSERT INTO processed_messages(message_id,feishu_thread_id,sender_type,sender_id,processed_at,pending) VALUES(?,?,?,?,?,?) ON CONFLICT(message_id) DO NOTHING", m.MessageID, m.FeishuThreadID, m.SenderType, m.SenderID, timestamp(m.ProcessedAt), m.Pending)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

// GetProcessedMessage 查询去重记录，找不到时返回 ErrNotFound。
func (s *Store) GetProcessedMessage(ctx context.Context, id string) (ProcessedMessage, error) {
	var m ProcessedMessage
	err := s.db.QueryRowContext(ctx, "SELECT message_id,feishu_thread_id,sender_type,sender_id,processed_at FROM processed_messages WHERE message_id=?", id).Scan(&m.MessageID, &m.FeishuThreadID, &m.SenderType, &m.SenderID, &m.ProcessedAt)
	return m, err
}

// AppendTopicMessage 写入话题对话明细，返回自增 ID。
func (s *Store) AppendTopicMessage(ctx context.Context, m TopicMessage) (int64, error) {
	return appendTopicMessage(ctx, s.db, m)
}

// appendTopicMessage 在独立写入和收件事务之间复用相同的校验与写入。
func appendTopicMessage(ctx context.Context, db inboxWriter, m TopicMessage) (int64, error) {
	if m.FeishuThreadID == "" || !validRole(m.Role) {
		return 0, fmt.Errorf("无效的话题 ID 或消息角色")
	}
	result, err := db.ExecContext(ctx, "INSERT INTO topic_messages(feishu_thread_id,feishu_msg_id,role,sender_name,content,created_at) VALUES(?,?,?,?,?,?)", m.FeishuThreadID, m.FeishuMsgID, m.Role, m.SenderName, m.Content, timestamp(m.CreatedAt))
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// ListTopicMessages 按插入顺序返回历史，limit=0 返回全部，正整数返回最近 N 条（仍按时间正序）。
func (s *Store) ListTopicMessages(ctx context.Context, threadID string, limit int) ([]TopicMessage, error) {
	if limit < 0 {
		return nil, fmt.Errorf("消息数量限制不能为负数")
	}
	query := "SELECT id,feishu_thread_id,feishu_msg_id,role,sender_name,content,created_at FROM topic_messages WHERE feishu_thread_id=? ORDER BY id ASC"
	args := []any{threadID}
	if limit > 0 {
		query = "SELECT * FROM (SELECT id,feishu_thread_id,feishu_msg_id,role,sender_name,content,created_at FROM topic_messages WHERE feishu_thread_id=? ORDER BY id DESC LIMIT ?) ORDER BY id ASC"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []TopicMessage{}
	for rows.Next() {
		var m TopicMessage
		if err := rows.Scan(&m.ID, &m.FeishuThreadID, &m.FeishuMsgID, &m.Role, &m.SenderName, &m.Content, &m.CreatedAt); err != nil {
			return nil, err
		}
		messages = append(messages, m)
	}
	return messages, rows.Err()
}
