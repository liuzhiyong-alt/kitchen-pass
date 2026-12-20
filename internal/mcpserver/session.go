package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

const (
	// ProtocolVersion 是当前首选的 MCP 协议版本。
	ProtocolVersion = "2025-06-18"
	sessionTTL      = 30 * time.Minute
	maxSessions     = 256
)

// Server 维护进程内 MCP 会话，并将业务工具调用委托给 Backend。
// Agent 在启动前注入，仅允许预定义管理操作。
type Server struct {
	Agent    AgentBackend
	backend  Backend
	audit    *store.Store
	onCalled func()
	mu       sync.Mutex
	sessions map[string]*session
}

// session 的所有字段均由 Server.mu 保护。
type session struct {
	version  string
	ready    bool
	lastSeen time.Time
	pending  map[string]context.CancelFunc
}

// New 创建 MCP Handler。audit 必须可用工具才允许调用；onCalled 可为 nil，
// 或由主控注入 UI 事件通知函数（通知中不携带调用正文）。
func New(backend Backend, audit *store.Store, onCalled func()) *Server {
	return &Server{backend: backend, audit: audit, onCalled: onCalled, sessions: make(map[string]*session)}
}

// Status 读取用于管理界面的会话数、工具定义及最近 50 条持久审计记录。
func (s *Server) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	s.expireLocked(time.Now())
	count := len(s.sessions)
	s.mu.Unlock()
	status := Status{Tools: Tools(), Sessions: count, RecentCalls: []store.MCPCallLog{}}
	if s.audit == nil {
		return status, errors.New("audit unavailable")
	}
	logs, err := s.audit.ListMCPCallLogs(ctx, 50)
	if err == nil {
		status.RecentCalls = logs
	}
	return status, err
}

// expireLocked 清理超时且无进行中请求的会话，避免会话表无界增长。
func (s *Server) expireLocked(now time.Time) {
	for id, entry := range s.sessions {
		if len(entry.pending) == 0 && now.Sub(entry.lastSeen) >= sessionTTL {
			delete(s.sessions, id)
		}
	}
}

// createSession 创建不可预测的会话 ID，并限制活动会话数量。
func (s *Server) createSession(version string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.expireLocked(now)
	if len(s.sessions) >= maxSessions {
		return "", errors.New("session limit")
	}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(key[:])
	s.sessions[id] = &session{version: version, lastSeen: now, pending: make(map[string]context.CancelFunc)}
	return id, nil
}

// getSession 校验会话是否存在并为有效访问续期。
func (s *Server) getSession(id string) (version string, ready, exists bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	s.expireLocked(now)
	entry, ok := s.sessions[id]
	if !ok {
		return "", false, false
	}
	entry.lastSeen = now
	return entry.version, entry.ready, true
}

// markReady 确认客户端完成初始化，不创建新的会话。
func (s *Server) markReady(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.sessions[id]; entry != nil {
		entry.ready = true
	}
}

// beginCall 将请求上下文与会话绑定，以支持取消通知和 DELETE 终止。
func (s *Server) beginCall(ctx context.Context, id, requestID string) (context.Context, func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.sessions[id]
	if entry == nil || entry.pending[requestID] != nil {
		return nil, nil, false
	}
	ctx, cancel := context.WithCancel(ctx)
	entry.pending[requestID] = cancel
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(entry.pending, requestID)
		entry.lastSeen = time.Now()
		s.mu.Unlock()
	}, true
}

// cancelCall 只取消本会话中的指定请求，不影响其他客户端。
func (s *Server) cancelCall(id, requestID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.sessions[id]; entry != nil {
		if cancel := entry.pending[requestID]; cancel != nil {
			cancel()
		}
	}
}

// deleteSession 终止指定会话及其未完成的调用。
func (s *Server) deleteSession(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if entry := s.sessions[id]; entry != nil {
		for _, cancel := range entry.pending {
			cancel()
		}
		delete(s.sessions, id)
	}
}

// supportedVersion 判断服务实现的 Streamable HTTP 协议版本。
func supportedVersion(version string) bool { return version == ProtocolVersion }
