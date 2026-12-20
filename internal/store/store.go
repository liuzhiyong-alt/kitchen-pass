// Package store 提供 Kitchen Pass 的本地 SQLite 数据访问层。
package store

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
	_ "modernc.org/sqlite"
)

// Store 持有数据库连接池；同一进程内串行化短事务，WAL 支持其他连接并发读取。
type Store struct{ db *sql.DB }

// Open 创建或打开数据库，初始化 WAL、超时和可重复执行的表迁移。
func Open(dir string) (*Store, error) {
	if err := appdir.Ensure(dir); err != nil {
		return nil, err
	}
	path, err := filepath.Abs(filepath.Join(dir, "kitchen-pass.db"))
	if err != nil {
		return nil, err
	}
	// 先以私密权限创建数据库，使 SQLite 创建 WAL 时继承数据库的权限。
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = appdir.PrivateFile(path)
	closeErr := file.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, closeErr
	}
	slash := filepath.ToSlash(path)
	if !strings.HasPrefix(slash, "/") {
		slash = "/" + slash
	}
	uri := url.URL{Scheme: "file", Path: slash, RawQuery: "_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := migrate(db); err != nil {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

// Close 释放连接并允许 SQLite 正常检查点和清理 WAL。
func (s *Store) Close() error { return s.db.Close() }

// migrate 将四张表和索引在同一事务内初始化，重复打开不会破坏已有数据。
func migrate(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	// 保留旧话题，缺少绑定来源的旧会话不能自动改投。
	for _, col := range []string{"t3_binding", "t3_run_id", "t3_pending"} {
		var n int
		if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('thread_mappings') WHERE name=?", col).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			if _, err := tx.Exec("ALTER TABLE thread_mappings ADD COLUMN " + col + " TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
		}
	}
	// 旧记录已处理完毕，不能把升级前的去重历史当成待执行任务。
	var pending int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('processed_messages') WHERE name='pending'").Scan(&pending); err != nil {
		return err
	}
	if pending == 0 {
		if _, err := tx.Exec("ALTER TABLE processed_messages ADD COLUMN pending TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("CREATE INDEX IF NOT EXISTS idx_pending_inbox ON processed_messages(processed_at) WHERE pending<>''"); err != nil {
		return err
	}
	// 只回填旧版末条已送达的反馈。迁移仅运行一次，避免再次关闭手动重开的任务。
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version == 0 {
		if _, err := tx.Exec(`UPDATE thread_mappings AS t SET status='done'
   WHERE status='active' AND t3_pending='' AND EXISTS (
    SELECT 1 FROM topic_messages m WHERE m.id=(SELECT max(id) FROM topic_messages WHERE feishu_thread_id=t.feishu_thread_id)
    AND m.role IN ('self-ai','peer-ai') AND m.feishu_msg_id<>''
    AND (trim(m.content) LIKE '【反馈】%' OR trim(m.content) LIKE '【结论】%'))`); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const schema = `
CREATE TABLE IF NOT EXISTS thread_mappings (
 feishu_thread_id TEXT PRIMARY KEY,
 chat_id TEXT NOT NULL,
 chat_name TEXT NOT NULL DEFAULT '',
 root_message_id TEXT NOT NULL,
 topic_title TEXT NOT NULL,
 participants_summary TEXT NOT NULL DEFAULT '',
 t3_thread_id TEXT NOT NULL DEFAULT '',
 consecutive_bot_turns INTEGER NOT NULL DEFAULT 0,
 last_duration_ms INTEGER NOT NULL DEFAULT 0,
 status TEXT NOT NULL DEFAULT 'active',
 created_at INTEGER NOT NULL,
 updated_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_thread_status_updated ON thread_mappings(status, updated_at DESC);
CREATE TABLE IF NOT EXISTS processed_messages (
 message_id TEXT PRIMARY KEY,
 feishu_thread_id TEXT NOT NULL,
 sender_type TEXT NOT NULL,
 sender_id TEXT NOT NULL,
 processed_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS topic_messages (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 feishu_thread_id TEXT NOT NULL,
 feishu_msg_id TEXT NOT NULL DEFAULT '',
 role TEXT NOT NULL,
 sender_name TEXT NOT NULL,
 content TEXT NOT NULL,
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_topic_msgs_thread ON topic_messages(feishu_thread_id, id ASC);
CREATE TABLE IF NOT EXISTS mcp_call_logs (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 client_name TEXT NOT NULL DEFAULT 't3-code',
 tool_name TEXT NOT NULL,
 summary TEXT NOT NULL DEFAULT '',
 status_code INTEGER NOT NULL,
 duration_ms INTEGER NOT NULL,
 created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mcp_logs_created ON mcp_call_logs(created_at DESC);
`
