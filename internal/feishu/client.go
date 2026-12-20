// Package feishu 封装本地应用身份的飞书消息与文档接入，不承担业务白名单或发送授权决策。
package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
)

const (
	FeishuDomain = "https://open.feishu.cn"
	LarkDomain   = "https://open.larksuite.com"
)

// Config 是本地保存的应用凭证；Domain 为空时使用中国飞书。
type Config struct {
	AppID     string
	AppSecret string `json:"-"`
	Domain    string
}

// Client 持有 SDK 配置，凭证不进入查询结果。应用身份由 SDK 自动维护 token。
type Client struct {
	config    *larkcore.Config
	http      *http.Client
	listening atomic.Bool
}

// New 创建只连接官方平台的客户端，不发起网络请求。
func New(cfg Config) (*Client, error) {
	if strings.TrimSpace(cfg.AppID) == "" || strings.TrimSpace(cfg.AppSecret) == "" {
		return nil, errors.New("feishu: credentials required")
	}
	if cfg.Domain == "" {
		cfg.Domain = FeishuDomain
	}
	if cfg.Domain != FeishuDomain && cfg.Domain != LarkDomain {
		return nil, errors.New("feishu: unsupported API domain")
	}
	return newClient(cfg, nil), nil
}

// newClient 允许包内测试替换传输，生产仅使用默认 HTTPS 传输，禁止重定向。
func newClient(cfg Config, transport http.RoundTripper) *Client {
	h := &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	c := &larkcore.Config{BaseUrl: cfg.Domain, AppId: cfg.AppID, AppSecret: cfg.AppSecret, AppType: larkcore.AppTypeSelfBuilt, EnableTokenCache: true, HttpClient: limitedHTTP{h}, Logger: quietLogger{}}
	larkcore.NewSerialization(c)
	return &Client{config: c, http: h}
}

// quietLogger 丢弃 SDK 原始日志，避免响应报文、凭证或文档正文出现在日志中。
type quietLogger struct{}

func (quietLogger) Debug(context.Context, ...interface{}) {}
func (quietLogger) Info(context.Context, ...interface{})  {}
func (quietLogger) Warn(context.Context, ...interface{})  {}
func (quietLogger) Error(context.Context, ...interface{}) {}

// ErrNetwork 标记无法确认请求结果的网络或 SDK 错误，不暴露地址与凭证。
var ErrNetwork = errors.New("feishu: network request failed")

// APIError 只保留操作名和数字状态，服务端自由文本可能含凭证，绝不透传。
type APIError struct {
	Operation  string
	StatusCode int
	Code       int
}

// Error 返回脱敏错误。
func (e *APIError) Error() string {
	return fmt.Sprintf("feishu: %s failed (HTTP %d, code %d)", e.Operation, e.StatusCode, e.Code)
}

// call 统一处理固定路径的 tenant OpenAPI 请求与错误脱敏。
func (c *Client) call(ctx context.Context, op, method, path string, query url.Values, body, result any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	resp, err := larkcore.Request(ctx, &larkcore.ApiReq{HttpMethod: method, ApiPath: path, QueryParams: larkcore.QueryParams(query), Body: body, SupportedAccessTokenTypes: []larkcore.AccessTokenType{larkcore.AccessTokenTypeTenant}}, c.config)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// SDK 换取 tenant token 失败时也可能返回业务错误，仅保留错误码。
		var codeError larkcore.CodeError
		if errors.As(err, &codeError) {
			return &APIError{Operation: op, Code: codeError.Code}
		}
		return fmt.Errorf("feishu: %s request failed: %w", op, ErrNetwork)
	}
	var envelope struct {
		Code *int `json:"code"`
	}
	if json.Unmarshal(resp.RawBody, &envelope) != nil || envelope.Code == nil {
		return fmt.Errorf("feishu: %s invalid response", op)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || *envelope.Code != 0 {
		return &APIError{op, resp.StatusCode, *envelope.Code}
	}
	if json.Unmarshal(resp.RawBody, result) != nil {
		return fmt.Errorf("feishu: %s invalid response data", op)
	}
	return nil
}

var idPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// validID 防止把任意 URL 或路径片段作为资源标识传入 SDK。
func validID(id string) bool { return idPattern.MatchString(id) }

// page 是飞书分页响应的公共结构。
type page[T any] struct {
	Items     []T    `json:"items"`
	HasMore   bool   `json:"has_more"`
	PageToken string `json:"page_token"`
}

// collectPages 保持查询参数和顺序，拒绝服务端重复/缺失游标导致的无限循环；limit=0 表示全部。
func collectPages[T any](ctx context.Context, query url.Values, limit int, fetch func(context.Context, url.Values) (page[T], error)) ([]T, error) {
	items := make([]T, 0)
	seen := map[string]bool{}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p, err := fetch(ctx, query)
		if err != nil {
			return nil, err
		}
		items = append(items, p.Items...)
		if limit > 0 && len(items) >= limit {
			return items[:limit], nil
		}
		if !p.HasMore {
			return items, nil
		}
		if p.PageToken == "" || seen[p.PageToken] {
			return nil, errors.New("feishu: invalid pagination cursor")
		}
		seen[p.PageToken] = true
		query.Set("page_token", p.PageToken)
	}
}
