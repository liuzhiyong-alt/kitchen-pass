package feishu

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

// ReadDocument 以机器人身份读取已授权 docx 或指向 docx 的 wiki 链接。
// URL 只用于提取文档 token，不向链接域名发请求，也不自动提升权限。
func (c *Client) ReadDocument(ctx context.Context, rawURL string) (string, error) {
	kind, token, err := documentToken(rawURL)
	if err != nil {
		return "", err
	}
	if kind == "sheets" {
		return c.readSheet(ctx, token, rawURL)
	}
	if kind == "wiki" {
		var r struct {
			Data struct {
				Node struct {
					ObjectType  string `json:"obj_type"`
					ObjectToken string `json:"obj_token"`
				} `json:"node"`
			} `json:"data"`
		}
		if err := c.call(ctx, "read wiki node", http.MethodGet, "/open-apis/wiki/v2/spaces/get_node", url.Values{"token": {token}}, nil, &r); err != nil {
			return "", err
		}
		if r.Data.Node.ObjectType == "sheet" && validID(r.Data.Node.ObjectToken) {
			return c.readSheet(ctx, r.Data.Node.ObjectToken, rawURL)
		}
		if r.Data.Node.ObjectType != "docx" || !validID(r.Data.Node.ObjectToken) {
			return "", errors.New("feishu: wiki node is not a supported docx document")
		}
		token = r.Data.Node.ObjectToken
	}
	var r struct {
		Data struct {
			Content *string `json:"content"`
		} `json:"data"`
	}
	if err := c.call(ctx, "read document", http.MethodGet, "/open-apis/docx/v1/documents/"+token+"/raw_content", nil, nil, &r); err != nil {
		return "", err
	}
	if r.Data.Content == nil {
		return "", errors.New("feishu: missing document content")
	}
	return *r.Data.Content, nil
}

// documentToken 仅接受官方文档域名和 docx/wiki 路径，拒绝用户信息、端口和任意路径。
func documentToken(raw string) (kind, token string, err error) {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Host == "" || u.Port() != "" || !officialHost(u.Hostname()) {
		return "", "", errors.New("feishu: unsupported document URL")
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) != 2 || (parts[0] != "docx" && parts[0] != "wiki" && parts[0] != "sheets") || !validID(parts[1]) {
		return "", "", errors.New("feishu: unsupported document path")
	}
	return parts[0], parts[1], nil
}

// officialHost 只匹配官方域名本身或其 DNS 子域，避免后缀伪装。
func officialHost(host string) bool {
	host = strings.ToLower(host)
	for _, domain := range []string{"feishu.cn", "larksuite.com", "larkoffice.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}
