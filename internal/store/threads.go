package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

const threadColumns = "feishu_thread_id, chat_id, chat_name, root_message_id, topic_title, participants_summary, t3_thread_id, t3_binding, t3_run_id, t3_pending, consecutive_bot_turns, last_duration_ms, status, created_at, updated_at"

// UpsertThread 写入完整话题状态，更新时保留最初创建时间。
func (s *Store) UpsertThread(ctx context.Context, t ThreadMapping) error {
	return upsertThread(ctx, s.db, t)
}

// upsertThread 在独立写入和收件事务之间复用相同的校验与写入。
func upsertThread(ctx context.Context, db inboxWriter, t ThreadMapping) error {
	if t.FeishuThreadID == "" || t.ChatID == "" || t.RootMessageID == "" {
		return fmt.Errorf("话题、群和根消息 ID 不能为空")
	}
	if t.Status == "" {
		t.Status = StatusActive
	}
	if !validStatus(t.Status) || t.ConsecutiveBotTurns < 0 || t.LastDurationMS < 0 {
		return fmt.Errorf("无效的话题状态、轮次或耗时")
	}
	t.CreatedAt = timestamp(t.CreatedAt)
	t.UpdatedAt = timestamp(t.UpdatedAt)
	_, err := db.ExecContext(ctx, `INSERT INTO thread_mappings (`+threadColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
 ON CONFLICT(feishu_thread_id) DO UPDATE SET chat_id=excluded.chat_id, chat_name=excluded.chat_name,
 root_message_id=excluded.root_message_id, topic_title=excluded.topic_title, participants_summary=excluded.participants_summary,
 t3_thread_id=excluded.t3_thread_id,t3_binding=excluded.t3_binding,t3_run_id=excluded.t3_run_id,t3_pending=excluded.t3_pending, consecutive_bot_turns=excluded.consecutive_bot_turns,
 last_duration_ms=excluded.last_duration_ms, status=excluded.status, updated_at=excluded.updated_at`,
		t.FeishuThreadID, t.ChatID, t.ChatName, t.RootMessageID, t.TopicTitle, t.ParticipantsSummary, t.T3ThreadID, t.T3Binding, t.T3RunID, t.T3Pending,
		t.ConsecutiveBotTurns, t.LastDurationMS, t.Status, t.CreatedAt, t.UpdatedAt)
	return err
}

// EnsureThread 创建主动发起的话题映射，不覆盖已经收到事件的同一话题状态。
func (s *Store) EnsureThread(ctx context.Context, t ThreadMapping) error {
	if t.FeishuThreadID == "" || t.ChatID == "" || t.RootMessageID == "" {
		return fmt.Errorf("话题、群和根消息 ID 不能为空")
	}
	now := timestamp(0)
	_, err := s.db.ExecContext(ctx, `INSERT INTO thread_mappings(feishu_thread_id,chat_id,chat_name,root_message_id,topic_title,participants_summary,status,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(feishu_thread_id) DO NOTHING`, t.FeishuThreadID, t.ChatID, t.ChatName, t.RootMessageID, t.TopicTitle, t.ParticipantsSummary, StatusActive, now, now)
	if err != nil {
		return err
	}
	current, err := s.GetThread(ctx, t.FeishuThreadID)
	if err != nil {
		return err
	}
	if current.ChatID != t.ChatID || current.RootMessageID != t.RootMessageID {
		return fmt.Errorf("已记录话题的位置不一致")
	}
	return nil
}

// TouchThread 更新最近活动时间，不覆盖其他 worker 写入的话题状态。
func (s *Store) TouchThread(ctx context.Context, id string) error {
	return updateThread(s.db.ExecContext(ctx, "UPDATE thread_mappings SET updated_at=? WHERE feishu_thread_id=?", timestamp(0), id))
}

// GetThread 按飞书话题 ID 查找，找不到时返回 ErrNotFound。
func (s *Store) GetThread(ctx context.Context, id string) (ThreadMapping, error) {
	return scanThread(s.db.QueryRowContext(ctx, "SELECT "+threadColumns+" FROM thread_mappings WHERE feishu_thread_id=?", id))
}

// ListThreads 按状态、群 ID、标题或参与者搜索，并支持轮次或耗时排序。
func (s *Store) ListThreads(ctx context.Context, f TopicFilter) ([]ThreadMapping, error) {
	query := "SELECT " + threadColumns + " FROM thread_mappings WHERE 1=1"
	var args []any
	if f.Status != "" {
		if !validStatus(f.Status) {
			return nil, fmt.Errorf("无效的话题过滤状态: %q", f.Status)
		}
		query += " AND status=?"
		args = append(args, f.Status)
	}
	if f.Group != "" {
		query += " AND chat_id=?"
		args = append(args, f.Group)
	}
	if f.Q != "" {
		query += " AND (instr(topic_title, ?) > 0 OR instr(participants_summary, ?) > 0 OR instr(chat_name, ?) > 0)"
		args = append(args, f.Q, f.Q, f.Q)
	}
	// 排序列和方向仅允许固定值，不能直接拼接用户输入。
	order := "updated_at"
	switch f.Sort {
	case "", "updated":
	case "turns":
		order = "consecutive_bot_turns"
	case "duration":
		order = "last_duration_ms"
	default:
		return nil, fmt.Errorf("无效的排序字段: %q", f.Sort)
	}
	dir := "DESC"
	switch strings.ToLower(f.Dir) {
	case "", "desc":
	case "asc":
		dir = "ASC"
	default:
		return nil, fmt.Errorf("无效的排序方向: %q", f.Dir)
	}
	rows, err := s.db.QueryContext(ctx, query+" ORDER BY "+order+" "+dir+", feishu_thread_id ASC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ThreadMapping{}
	for rows.Next() {
		item, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

// ResetTurns 归零 Bot 轮次，已收敛话题需要显式重开。
func (s *Store) ResetTurns(ctx context.Context, id string) error {
	return updateThread(s.db.ExecContext(ctx, "UPDATE thread_mappings SET consecutive_bot_turns=0, status=CASE WHEN status='done' THEN status ELSE ? END, updated_at=? WHERE feishu_thread_id=?", StatusActive, timestamp(0), id))
}

// SetPaused 显式设置或解除话题暂停，避免 HTTP 请求重试导致反复切换。
func (s *Store) SetPaused(ctx context.Context, id string, paused bool) error {
	status := StatusActive
	if paused {
		status = StatusPaused
	}
	return updateThread(s.db.ExecContext(ctx, "UPDATE thread_mappings SET status=?, updated_at=? WHERE feishu_thread_id=? AND status<>?", status, timestamp(0), id, StatusDone))
}

// updateThread 将未匹配到话题的更新统一转换成 ErrNotFound。
func updateThread(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return ErrNotFound
	}
	return nil
}

// scanThread 同时适配单行和多行查询，保持字段顺序一致。
func scanThread(row interface{ Scan(...any) error }) (ThreadMapping, error) {
	var t ThreadMapping
	err := row.Scan(&t.FeishuThreadID, &t.ChatID, &t.ChatName, &t.RootMessageID, &t.TopicTitle, &t.ParticipantsSummary,
		&t.T3ThreadID, &t.T3Binding, &t.T3RunID, &t.T3Pending, &t.ConsecutiveBotTurns, &t.LastDurationMS, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	return t, err
}

// IsFeedback 判断明确的协作结束标记，调用方需单独验证角色、收件身份及平台回执。
func IsFeedback(content string) bool {
	text := strings.TrimSpace(content)
	return strings.HasPrefix(text, "【反馈】") || strings.HasPrefix(text, "【结论】")
}

// SetDone 切换话题完成状态，重开时保留本地会话关联。
func (s *Store) SetDone(ctx context.Context, id string, done bool) error {
	status := StatusActive
	if done {
		status = StatusDone
	}
	// 重开已完成话题时给新任务独立的轮次额度，重复调用不能重置活跃话题。
	return updateThread(s.db.ExecContext(ctx, "UPDATE thread_mappings SET consecutive_bot_turns=CASE WHEN status='done' AND ?='active' THEN 0 ELSE consecutive_bot_turns END,status=?, updated_at=? WHERE feishu_thread_id=?", status, status, timestamp(0), id))
}

// SavePendingDraft 将本轮的恢复标记原子替换为草稿，审批期间退出仍能找回内容。
func (s *Store) SavePendingDraft(ctx context.Context, id, runID, name, content string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	// 只有原轮仍可处理时才写入，避免覆盖暂停、收敛和其他轮次。
	err = updateThread(tx.ExecContext(ctx, `UPDATE thread_mappings SET t3_pending='',status=? WHERE feishu_thread_id=? AND t3_run_id=? AND t3_pending<>'' AND status IN (?,?)`, StatusActive, id, runID, StatusActive, StatusT3Waiting))
	if err != nil {
		return 0, err
	}
	row, err := tx.ExecContext(ctx, `INSERT INTO topic_messages(feishu_thread_id,role,sender_name,content,created_at) VALUES(?,?,?,?,?)`, id, RoleSelfAI, name, "[未发送] "+content, timestamp(0))
	if err != nil {
		return 0, err
	}
	key, err := row.LastInsertId()
	if err != nil {
		return 0, err
	}
	return key, tx.Commit()
}

// MarkDraftSent 仅用平台回执更新对应的本地草稿，不产生重复的回复记录。
func (s *Store) MarkDraftSent(ctx context.Context, id string, key int64, messageID, content string) error {
	return updateThread(s.db.ExecContext(ctx, `UPDATE topic_messages SET feishu_msg_id=?,content=? WHERE id=? AND feishu_thread_id=? AND role=? AND feishu_msg_id='' AND content=?`, messageID, content, key, id, RoleSelfAI, "[未发送] "+content))
}

// FinishRetry 仅修正原失败任务，迟到的回执不能覆盖新任务或手动操作。
func (s *Store) FinishRetry(ctx context.Context, thread string, last int64, content string) error {
	status := StatusActive
	if IsFeedback(content) {
		status = StatusDone
	}
	_, err := s.db.ExecContext(ctx, `UPDATE thread_mappings SET status=?,updated_at=? WHERE feishu_thread_id=? AND status='error'
 AND (SELECT max(id) FROM topic_messages WHERE feishu_thread_id=?)=?`, status, timestamp(0), thread, thread, last)
	return err
}
