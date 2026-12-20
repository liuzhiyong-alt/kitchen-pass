package mcpserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	toolList         = "feishu_list_colleagues"
	toolAsk          = "feishu_ask_colleague"
	toolRead         = "feishu_read_thread"
	toolReply        = "feishu_reply_thread"
	maxBody          = 128 << 10
	maxResult        = 1 << 20
	defaultReadLimit = 50
	maxReadLimit     = 200
)

// Tools 返回全新的工具清单，避免管理 UI 或调用者修改服务端校验定义。
func Tools() []Tool {
	return append([]Tool{
		newTool(toolList, "读取团队通讯录及白名单群状态", true, map[string]any{}),
		newTool(toolAsk, "按使用者的目标发起协作。指定一位同事时设置 wait_seconds 等待反馈与消息凭据，超时请读取原话题，不要重复发起", false, map[string]any{
			"wait_seconds": map[string]any{"type": "integer", "minimum": 1, "maximum": 300},
			"colleagues":   stringArray(1, 20, 128), "title": stringSchema(200), "question": stringSchema(12000),
			"doc_urls": stringArray(0, 20, 2048), "chat_id": stringSchema(256),
		}, "colleagues", "title", "question"),
		newTool(toolRead, "读取话题记录并标注人类与 AI 发送者", true, map[string]any{
			"thread_id": stringSchema(256), "limit": map[string]any{"type": "integer", "minimum": 1, "maximum": maxReadLimit, "default": defaultReadLimit},
		}, "thread_id"),
		newTool(toolReply, "请求本地用户批准后回复已有话题；不会自动发送", false, map[string]any{
			"thread_id": stringSchema(256), "content": stringSchema(12000),
			"mention_colleagues": stringArray(0, 20, 128), "mention_humans": stringArray(0, 20, 128),
		}, "thread_id", "content"),
	}, agentTools()...)
}

// newTool 构造只允许声明字段的 JSON Schema，并标记工具的只读属性。
func newTool(name, description string, readOnly bool, properties map[string]any, required ...string) Tool {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return Tool{Name: name, Description: description, InputSchema: schema, Annotations: map[string]any{
		"readOnlyHint": readOnly, "destructiveHint": !readOnly, "idempotentHint": readOnly, "openWorldHint": !readOnly,
	}}
}

// stringSchema 和 stringArray 定义工具字段的字符数、数量约束。
func stringSchema(max int) map[string]any {
	return map[string]any{"type": "string", "minLength": 1, "maxLength": max}
}

func stringArray(min, max, length int) map[string]any {
	return map[string]any{"type": "array", "minItems": min, "maxItems": max, "items": stringSchema(length)}
}

// decodeObject 拒绝非对象、重复键及额外 JSON 值，以消除请求解释歧义。
func decodeObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("invalid UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil, errors.New("expected object")
	}
	fields := make(map[string]json.RawMessage)
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok || fields[key] != nil {
			return nil, errors.New("duplicate or invalid key")
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil, err
		}
		fields[key] = value
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("trailing JSON")
	}
	return fields, nil
}

// decodeArguments 按工具公开 schema 校验后转换为类型化参数，不接受 null 或未知字段。
func decodeArguments(raw json.RawMessage, tool Tool, dst any) error {
	if len(raw) == 0 {
		raw = json.RawMessage(`{}`)
	}
	fields, err := decodeObject(raw)
	if err != nil {
		return err
	}
	properties := tool.InputSchema["properties"].(map[string]any)
	if required, ok := tool.InputSchema["required"].([]string); ok {
		for _, key := range required {
			if fields[key] == nil {
				return errors.New("missing required argument")
			}
		}
	}
	for key, value := range fields {
		schema, ok := properties[key].(map[string]any)
		if !ok || !validValue(value, schema) {
			return errors.New("invalid argument")
		}
	}
	return json.Unmarshal(raw, dst)
}

// validValue 校验本服务支持的schema 字段类型及其范围。
func validValue(raw json.RawMessage, schema map[string]any) bool {
	if bytes.Equal(raw, []byte("null")) {
		return false
	}
	switch schema["type"] {
	case "boolean":
		var value bool
		return json.Unmarshal(raw, &value) == nil
	case "object":
		var value map[string]json.RawMessage
		return decodeArguments(raw, Tool{InputSchema: schema}, &value) == nil
	case "string":
		var value string
		if json.Unmarshal(raw, &value) != nil || utf8.RuneCountInString(value) > schema["maxLength"].(int) || (strings.TrimSpace(value) == "" && schema["minLength"] != 0) {
			return false
		}
		if options, ok := schema["enum"].([]string); ok {
			return slices.Contains(options, value)
		}
		return true
	case "integer":
		var value int
		return json.Unmarshal(raw, &value) == nil && value >= schema["minimum"].(int) && value <= schema["maximum"].(int)
	case "array":
		var values []json.RawMessage
		if json.Unmarshal(raw, &values) != nil || len(values) < schema["minItems"].(int) || len(values) > schema["maxItems"].(int) {
			return false
		}
		for _, value := range values {
			if !validValue(value, schema["items"].(map[string]any)) {
				return false
			}
		}
		return true
	}
	return false
}

// validDocURLs 仅允许普通 HTTP(S) 链接，禁止内嵌认证信息；不访问链接。
func validDocURLs(values []string) bool {
	for _, value := range values {
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return false
		}
	}
	return true
}
