package store

import (
	"context"
	"database/sql"
	"errors"
)

type inboxWriter interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

// ListInbox 按接收顺序读取尚未开始处理的入站任务。旧去重记录不参与恢复。
func (s *Store) ListInbox(ctx context.Context) ([]ProcessedMessage, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT message_id,feishu_thread_id,pending FROM processed_messages WHERE pending<>'' ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProcessedMessage
	for rows.Next() {
		var m ProcessedMessage
		if err := rows.Scan(&m.MessageID, &m.FeishuThreadID, &m.Pending); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// StartInbox 将领取、话题状态和入站记录一并提交，事务失败时仍可恢复，提交后绝不盲目重投。
func (s *Store) StartInbox(ctx context.Context, t ThreadMapping, m TopicMessage) error {
	if m.FeishuThreadID != t.FeishuThreadID {
		return errors.New("收件话题不匹配")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, "UPDATE processed_messages SET pending='' WHERE message_id=? AND feishu_thread_id=? AND pending<>''", m.FeishuMsgID, t.FeishuThreadID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return errors.New("消息已领取或取消")
	}
	if err = upsertThread(ctx, tx, t); err != nil {
		return err
	}
	if _, err = appendTopicMessage(ctx, tx, m); err != nil {
		return err
	}
	return tx.Commit()
}

// DiscardInbox 清除不再获准执行的任务，保留去重标识。
func (s *Store) DiscardInbox(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE processed_messages SET pending='' WHERE message_id=?", id)
	return err
}

// SkipInbox 显式取消话题时，防止其排队事件因重启而重新执行。
func (s *Store) SkipInbox(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "UPDATE processed_messages SET pending=json_set(pending,'$.Skip',json('true')) WHERE feishu_thread_id=? AND pending<>''", id)
	return err
}

// MarkDispatchUnknown 将不确定的交接转为可见记录，原子清除标记，避免下次启动重复提醒。
func (s *Store) MarkDispatchUnknown(ctx context.Context, id, marker string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE thread_mappings SET t3_pending='',status=CASE WHEN status IN ('paused','done') THEN status ELSE 'error' END,updated_at=? WHERE feishu_thread_id=? AND t3_pending=?`, timestamp(0), id, marker)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return err
	}
	if _, err = appendTopicMessage(ctx, tx, TopicMessage{FeishuThreadID: id, Role: RoleGuard, SenderName: "协作护栏", Content: "上次退出时还未确认 T3 是否接到任务。请先核对会话和飞书原话题，系统不会自动重复提交。"}); err != nil {
		return err
	}
	return tx.Commit()
}
