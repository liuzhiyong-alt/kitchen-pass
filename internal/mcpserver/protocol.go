package mcpserver

import (
	"encoding/json"
	"net/http"
)

// initialize 验证 MCP 握手参数，协商协议版本并返回新的会话 ID。
func (s *Server) initialize(w http.ResponseWriter, msg rpcRequest) {
	var params struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
		ClientInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"clientInfo"`
	}
	if json.Unmarshal(msg.params, &params) != nil || params.ProtocolVersion == "" || params.Capabilities == nil || params.ClientInfo.Name == "" || params.ClientInfo.Version == "" {
		writeRPCError(w, http.StatusOK, msg.id, -32602, "Invalid initialize parameters")
		return
	}
	version := params.ProtocolVersion
	if !supportedVersion(version) {
		version = ProtocolVersion
	}
	id, err := s.createSession(version)
	if err != nil {
		writeRPCError(w, http.StatusServiceUnavailable, msg.id, -32603, "Session unavailable")
		return
	}
	w.Header().Set(sessionHeader, id)
	writeRPC(w, msg.id, map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]any{"tools": map[string]any{"listChanged": false}},
		"serverInfo":      map[string]any{"name": "kitchen-pass", "version": "1.0.0"},
	})
}

// notification 只处理握手确认及请求取消；其它通知或客户端响应仅确认接收。
// 尤其不能通过缺少 ID 的 tools/call 通知触发工具副作用。
func (s *Server) notification(w http.ResponseWriter, sessionID string, msg rpcRequest) {
	switch msg.method {
	case "notifications/initialized":
		s.markReady(sessionID)
	case "notifications/cancelled":
		fields, err := decodeObject(msg.params)
		if err == nil && validID(fields["requestId"]) {
			s.cancelCall(sessionID, requestKey(fields["requestId"]))
		}
	}
	w.WriteHeader(http.StatusAccepted)
}

// dispatch 仅暴露 ping 和四工具发现/调用；非初始化会话不能使用工具。
func (s *Server) dispatch(w http.ResponseWriter, r *http.Request, sessionID, version string, ready bool, msg rpcRequest) {
	if msg.method == "ping" {
		writeRPC(w, msg.id, map[string]any{})
		return
	}
	if !ready {
		writeRPCError(w, http.StatusOK, msg.id, -32002, "Session not initialized")
		return
	}
	switch msg.method {
	case "tools/list":
		if !validListParams(msg.params) {
			writeRPCError(w, http.StatusOK, msg.id, -32602, "Invalid list parameters")
			return
		}
		writeRPC(w, msg.id, map[string]any{"tools": Tools()})
	case "tools/call":
		ctx, finish, ok := s.beginCall(r.Context(), sessionID, requestKey(msg.id))
		if !ok {
			writeRPCError(w, http.StatusOK, msg.id, -32600, "Duplicate or expired request")
			return
		}
		defer finish()
		s.callTool(w, ctx, version, msg)
	default:
		writeRPCError(w, http.StatusOK, msg.id, -32601, "Method not found")
	}
}

// validListParams 支持无游标的一页工具清单及 MCP 保留的 _meta 对象。
func validListParams(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	fields, err := decodeObject(raw)
	if err != nil {
		return false
	}
	for key, value := range fields {
		if key != "_meta" {
			return false
		}
		if _, err := decodeObject(value); err != nil {
			return false
		}
	}
	return true
}
