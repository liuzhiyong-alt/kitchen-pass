package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"
)

const (
	protocolVersion  = "2025-06-18"
	maxResponseBytes = 2 << 20
)

// mcpClient 是内部使用的 MCP 会话；不向调用者暴露任意工具调用接口。
type mcpClient struct {
	endpoint string
	token    string
	http     *http.Client
	session  string
	nextID   int
	tools    map[string]bool
}

// newMCPClient 只接收 discover 已验证的 IP literal origin；禁用系统代理与重定向。
func newMCPClient(origin, token string) *mcpClient {
	return &mcpClient{
		endpoint: origin + "/mcp", token: token,
		http: &http.Client{
			Transport:     &http.Transport{},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

// rpcResponse 是 JSON-RPC 2.0 请求对应的返回信封。
type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

// initialize 验证真实 T3 服务标识、协议版本及 tools 能力，再完成 MCP 初始化通知。
func (c *mcpClient) initialize(ctx context.Context) (string, string, error) {
	var result struct {
		ProtocolVersion string                         `json:"protocolVersion"`
		ServerInfo      struct{ Name, Version string } `json:"serverInfo"`
		Capabilities    struct {
			Tools *struct{} `json:"tools"`
		} `json:"capabilities"`
	}
	err := c.call(ctx, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "Kitchen Pass", "version": "1.0"},
	}, &result)
	if err != nil {
		return "", "", err
	}
	if result.ProtocolVersion != protocolVersion || result.ServerInfo.Name != "T3 Code" || result.Capabilities.Tools == nil {
		return "", "", errors.New("MCP 服务身份、协议版本或工具能力不匹配")
	}
	if err := c.notify(ctx, "notifications/initialized", nil); err != nil {
		return "", "", err
	}
	version := result.ServerInfo.Version
	if c.token != "" && strings.Contains(version, c.token) {
		version = ""
	}
	return result.ProtocolVersion, version, nil
}

// listTools 只读取工具元数据，不执行工具；验证返回是工具列表即可确认协议可用。
func (c *mcpClient) listTools(ctx context.Context) error {
	var result struct {
		Tools []struct {
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := c.call(ctx, "tools/list", map[string]any{}, &result); err != nil {
		return err
	}
	if result.Tools == nil {
		return errors.New("MCP 工具清单格式无效")
	}
	c.tools = make(map[string]bool)
	for _, tool := range result.Tools {
		c.tools[tool.Name] = true
		if tool.Name == "" {
			return errors.New("MCP 工具清单格式无效")
		}
	}
	return nil
}

// call 发起固定的协议层请求；取消时尽力通知服务端取消同一请求，不触及任何 T3 线程。
func (c *mcpClient) call(ctx context.Context, method string, params, out any) error {
	c.nextID++
	id := c.nextID
	body := map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
	response, err := c.send(ctx, http.MethodPost, body)
	if err == nil {
		defer response.Body.Close()
		if method == "initialize" {
			c.session = response.Header.Get("Mcp-Session-Id")
		}
		var data json.RawMessage
		data, err = readResponse(response, id)
		if err == nil && json.Unmarshal(data, out) != nil {
			err = errors.New("MCP 返回结果格式无效")
		}
	}
	if ctx.Err() != nil {
		if c.session != "" {
			cleanup, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			_ = c.notify(cleanup, "notifications/cancelled", map[string]any{"requestId": id, "reason": "request cancelled"})
		}
		return ctx.Err()
	}
	return err
}

// notify 发送无 ID 的协议通知，应得到空响应。
func (c *mcpClient) notify(ctx context.Context, method string, params any) error {
	body := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		body["params"] = params
	}
	response, err := c.send(ctx, http.MethodPost, body)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusAccepted && response.StatusCode != http.StatusOK {
		return errors.New("MCP 通知未被接受")
	}
	return nil
}

// send 负责认证、协议头与会话头。任何异常仅报告状态，不返回请求、凭据或服务端原始错误。
func (c *mcpClient) send(ctx context.Context, method string, payload any) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return nil, errors.New("MCP 请求编码失败")
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint, body)
	if err != nil {
		return nil, errors.New("MCP 请求创建失败")
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", protocolVersion)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		if resp.StatusCode == 502 || resp.StatusCode == 503 || resp.StatusCode == 504 {
			return nil, ErrUnavailable
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, fmt.Errorf("T3 MCP 需要有效的授权凭据 (HTTP %d)", resp.StatusCode)
		}
		return nil, fmt.Errorf("MCP 请求失败 (HTTP %d)", resp.StatusCode)
	}
	return resp, nil
}

// close 终止本次探测的 MCP 会话，仅清理本客户端会话，不取消 T3 工作线程。
func (c *mcpClient) close() {
	defer c.http.CloseIdleConnections()
	if c.session == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	response, err := c.send(ctx, http.MethodDelete, nil)
	if err == nil {
		response.Body.Close()
	}
}

// readResponse 接收 JSON 单包或标准 SSE 事件，并按 JSON-RPC 请求 ID 匹配响应。
func readResponse(resp *http.Response, id int) (json.RawMessage, error) {
	mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	reader := io.LimitReader(resp.Body, maxResponseBytes+1)
	switch mediaType {
	case "application/json":
		data, err := io.ReadAll(reader)
		if err != nil {
			return nil, ErrUnavailable
		}
		if len(data) > maxResponseBytes {
			return nil, errors.New("MCP JSON 响应读取失败")
		}
		result, matched, err := decodeResponse(data, id)
		if err != nil {
			return nil, err
		}
		if !matched {
			return nil, errors.New("MCP 响应 ID 不匹配")
		}
		return result, nil
	case "text/event-stream":
		return readSSE(reader, id)
	default:
		return nil, errors.New("MCP 响应类型不是 JSON 或 SSE")
	}
}

// readSSE 合并同一事件多行 data，忽略心跳与其他请求的通知，仅返回匹配的响应。
func readSSE(reader io.Reader, id int) (json.RawMessage, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4096), maxResponseBytes)
	var lines []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if len(lines) == 0 {
				continue
			}
			data := []byte(strings.Join(lines, "\n"))
			lines = nil
			result, matched, err := decodeResponse(data, id)
			if err != nil || matched {
				return result, err
			}
			continue
		}
		if field, value, ok := strings.Cut(line, ":"); ok && field == "data" {
			lines = append(lines, strings.TrimPrefix(value, " "))
		}
	}
	if scanner.Err() != nil {
		return nil, ErrUnavailable
	}
	return nil, errors.New("MCP SSE 流未返回匹配响应")
}

// decodeResponse 检查信封版本和 ID，不转发远端原始错误内容。
func decodeResponse(data []byte, id int) (json.RawMessage, bool, error) {
	var response rpcResponse
	if json.Unmarshal(data, &response) != nil || response.JSONRPC != "2.0" {
		return nil, false, errors.New("MCP JSON-RPC 响应无效")
	}
	var responseID int
	if json.Unmarshal(response.ID, &responseID) != nil || responseID != id {
		return nil, false, nil
	}
	if len(response.Error) > 0 || len(response.Result) == 0 || bytes.Equal(response.Result, []byte("null")) {
		return nil, true, errors.New("MCP JSON-RPC 请求失败")
	}
	return response.Result, true, nil
}

// tool 只解析指定工具结果。服务端错误可能含本机路径、正文或凭证，只映射已知错误码。
func (c *mcpClient) tool(ctx context.Context, name string, args map[string]any, out any) error {
	var result struct {
		IsError           bool
		StructuredContent json.RawMessage
		Content           []struct{ Type, Text string }
	}
	if err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": args}, &result); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	raw := result.StructuredContent
	if len(raw) == 0 && len(result.Content) > 0 && result.Content[0].Type == "text" {
		raw = []byte(result.Content[0].Text)
	}
	var failure struct {
		Code  string
		Error struct{ Code string }
	}
	_ = json.Unmarshal(raw, &failure)
	if failure.Code == "" {
		failure.Code = failure.Error.Code
	}
	switch failure.Code {
	case "capability_denied":
		return fmt.Errorf("%s: T3 授权不足，请检查应用权限", name)
	case "runtime_mode_escalation_denied":
		return errors.New("目标会话权限超出当前 T3 授权，请检查绑定")
	case "thread_not_found", "invalid_request":
		return fmt.Errorf("%s: T3 目标失效或参数无效，请检查配置", name)
	}
	if result.IsError || failure.Code != "" {
		return fmt.Errorf("%s: T3 拒绝或未完成请求", name)
	}
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, out) != nil {
		return fmt.Errorf("%s: T3 工具响应格式无效", name)
	}
	return nil
}

// ErrUnavailable 只表示暂时无法连接，不包含权限、参数或协议错误。
var ErrUnavailable = errors.New("本机 MCP 连接失败")
