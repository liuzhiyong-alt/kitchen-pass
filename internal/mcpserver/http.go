package mcpserver

import (
	"encoding/json"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	sessionHeader = "Mcp-Session-Id"
	versionHeader = "Mcp-Protocol-Version"
)

// rpcRequest 是经过 JSON-RPC 信封检查的消息；空 ID 表示通知。
type rpcRequest struct {
	id     json.RawMessage
	method string
	params json.RawMessage
}

// ServeHTTP 实现 Streamable HTTP 单请求 JSON 响应模式。服务不主动发起请求，
// 因此 GET SSE 返回规范允许的 405；DELETE 释放会话。
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !localRequest(r) {
		http.Error(w, "local access required", http.StatusForbidden)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.URL.Path != "/mcp" {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.Header().Set("Allow", "POST, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if len(r.Header.Values(sessionHeader)) > 1 || len(r.Header.Values(versionHeader)) > 1 {
		http.Error(w, "invalid MCP headers", http.StatusBadRequest)
		return
	}
	version := r.Header.Get(versionHeader)
	if version != "" && !supportedVersion(version) {
		http.Error(w, "unsupported MCP protocol version", http.StatusBadRequest)
		return
	}
	id := r.Header.Get(sessionHeader)
	if r.Method == http.MethodDelete {
		if _, _, ok := s.requireSession(w, id, version); !ok {
			return
		}
		s.deleteSession(id)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if !acceptsJSON(r.Header.Values("Accept")) {
		http.Error(w, "Accept must include application/json and text/event-stream", http.StatusNotAcceptable)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		http.Error(w, "JSON required", http.StatusUnsupportedMediaType)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
	if err != nil {
		http.Error(w, "request body unavailable or too large", http.StatusRequestEntityTooLarge)
		return
	}
	msg, code := parseRPC(body)
	if code != 0 {
		writeRPCError(w, http.StatusBadRequest, nil, code, "Invalid JSON-RPC message")
		return
	}
	if msg.method == "initialize" && msg.id != nil {
		if id != "" {
			http.Error(w, "initialize must not carry a session ID", http.StatusBadRequest)
			return
		}
		s.initialize(w, msg)
		return
	}
	negotiated, ready, ok := s.requireSession(w, id, version)
	if !ok {
		return
	}
	if msg.id == nil || msg.method == "" {
		s.notification(w, id, msg)
		return
	}
	s.dispatch(w, r, id, negotiated, ready, msg)
}

// localRequest 拒绝非 loopback、DNS 重绑定和跨来源网页，不信任转发头。
func localRequest(r *http.Request) bool {
	remote, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(remote).IsLoopback() {
		return false
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.TrimSuffix(strings.TrimPrefix(r.Host, "["), "]")
	}
	if host != "localhost" && !net.ParseIP(host).IsLoopback() {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	u, err := url.Parse(origins[0])
	return err == nil && u.Scheme == "http" && u.Host == r.Host && u.User == nil && u.Path == "" && u.RawQuery == "" && !u.ForceQuery && u.Fragment == "" && origins[0] == "http://"+r.Host
}

// acceptsJSON 检查客户端声明可接受规范要求的两种响应媒体类型。
func acceptsJSON(headers []string) bool {
	var acceptsJSON, acceptsSSE bool
	for _, value := range strings.Split(strings.Join(headers, ","), ",") {
		media, params, err := mime.ParseMediaType(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		if q, ok := params["q"]; ok {
			weight, err := strconv.ParseFloat(q, 64)
			if err != nil || !(weight > 0 && weight <= 1) {
				continue
			}
		}
		if media == "application/json" {
			acceptsJSON = true
		}
		if media == "text/event-stream" {
			acceptsSSE = true
		}
	}
	return acceptsJSON && acceptsSSE
}

// parseRPC 拒绝批处理（2025-06-18 已移除）、重复键和非法请求标识。
func parseRPC(body []byte) (rpcRequest, int) {
	if !json.Valid(body) {
		return rpcRequest{}, -32700
	}
	fields, err := decodeObject(body)
	if err != nil || string(fields["jsonrpc"]) != `"2.0"` {
		return rpcRequest{}, -32600
	}
	msg := rpcRequest{id: fields["id"], params: fields["params"]}
	if msg.id != nil && !validID(msg.id) {
		return rpcRequest{}, -32600
	}
	if raw := fields["method"]; raw != nil {
		if json.Unmarshal(raw, &msg.method) != nil || msg.method == "" || fields["result"] != nil || fields["error"] != nil {
			return rpcRequest{}, -32600
		}
		if msg.params != nil {
			if _, err := decodeObject(msg.params); err != nil {
				return rpcRequest{}, -32600
			}
		}
	} else if msg.id == nil || (fields["result"] == nil) == (fields["error"] == nil) {
		return rpcRequest{}, -32600
	}
	return msg, 0
}

// validID 只接受 MCP 允许的字符串或整数型请求标识，并设置长度上限。
func validID(id json.RawMessage) bool {
	if len(id) == 0 || len(id) > 256 {
		return false
	}
	if id[0] == '"' {
		var value string
		return json.Unmarshal(id, &value) == nil
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

// requestKey 规范化字符串 ID，以便取消通知正确匹配等价 JSON 转义形式。
func requestKey(id json.RawMessage) string {
	if id[0] == '"' {
		var value string
		_ = json.Unmarshal(id, &value)
		return "s:" + value
	}
	value, _ := strconv.ParseInt(string(id), 10, 64)
	return "n:" + strconv.FormatInt(value, 10)
}

// requireSession 将未知/已删除会话与缺少会话区分，便于客户端重新初始化。
func (s *Server) requireSession(w http.ResponseWriter, id, version string) (string, bool, bool) {
	if id == "" {
		http.Error(w, "session ID required", http.StatusBadRequest)
		return "", false, false
	}
	negotiated, ready, ok := s.getSession(id)
	if !ok {
		http.Error(w, "session not found", http.StatusNotFound)
		return "", false, false
	}
	if version != "" && version != negotiated {
		http.Error(w, "protocol version mismatch", http.StatusBadRequest)
		return "", false, false
	}
	return negotiated, ready, true
}

// writeRPC 和 writeRPCError 保留原始 ID，不回显用户提供的错误文本。
func writeRPC(w http.ResponseWriter, id json.RawMessage, result any) {
	writeJSON(w, http.StatusOK, map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
}

func writeRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, message string) {
	writeJSON(w, status, map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
}

// writeJSON 返回单条 JSON-RPC 消息，而非 SSE 事件流。
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
