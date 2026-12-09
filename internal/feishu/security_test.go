package feishu

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestRepeatedCursor 拒绝服务端循环分页，不返回不完整结果。
func TestRepeatedCursor(t *testing.T) {
	calls := 0
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		return response(r, 200, `{"code":0,"data":{"has_more":true,"page_token":"same","items":[{"chat_id":"oc_test"}]}}`), nil
	})
	groups, err := c.ListGroups(context.Background())
	if err == nil || groups != nil || calls != 2 {
		t.Fatalf("pagination result: %v, %v, %d", groups, err, calls)
	}
}

// TestRedirectBlocked 确认官方 API 响应重定向时不会把请求转发到外部地址。
func TestRedirectBlocked(t *testing.T) {
	calls := 0
	c := mockClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		resp := response(r, http.StatusTemporaryRedirect, `{"code":1,"msg":"fake-secret"}`)
		resp.Header.Set("Location", "https://example.invalid/receive")
		return resp, nil
	})
	_, err := c.ListGroups(context.Background())
	if err == nil || calls != 1 || strings.Contains(err.Error(), "fake-secret") {
		t.Fatalf("redirect result %v, %d", err, calls)
	}
}

// TestCredentialError 验证 SDK token 交换错误只返回数字错误码，不透传响应正文。
func TestCredentialError(t *testing.T) {
	c := newClient(Config{AppID: "cli_bad_credentials", AppSecret: "secret-value", Domain: FeishuDomain}, transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/open-apis/auth/v3/tenant_access_token/internal" {
			t.Error("unexpected API call")
		}
		return response(r, 200, `{"code":10014,"msg":"secret-value and potential-token"}`), nil
	}))
	_, err := c.Test(context.Background())
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Code != 10014 || strings.Contains(err.Error(), "secret-value") || strings.Contains(err.Error(), "potential-token") {
		t.Fatalf("unexpected credential error: %v", err)
	}
}

// TestLarkAPIHost 验证国际版请求和 token 都使用配置的官方域名。
func TestLarkAPIHost(t *testing.T) {
	c := newClient(Config{AppID: "cli_lark_domain", AppSecret: "fake-secret", Domain: LarkDomain}, transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "open.larksuite.com" {
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		if r.URL.Path == "/open-apis/auth/v3/tenant_access_token/internal" {
			return response(r, 200, `{"code":0,"tenant_access_token":"fake-lark-token","expire":7200}`), nil
		}
		if r.Header.Get("Authorization") != "Bearer fake-lark-token" {
			t.Error("wrong token")
		}
		return response(r, 200, `{"code":0,"data":{"items":[]}}`), nil
	}))
	if _, err := c.ListGroups(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// TestPaginationLimit 确认上层 limit 截断结果且无需额外请求。
func TestPaginationLimit(t *testing.T) {
	calls := 0
	items, err := collectPages(context.Background(), url.Values{}, 2, func(context.Context, url.Values) (page[int], error) {
		calls++
		return page[int]{Items: []int{1, 2, 3}, HasMore: true, PageToken: "next"}, nil
	})
	if err != nil || len(items) != 2 || calls != 1 {
		t.Fatalf("unexpected limit %v %v %d", items, err, calls)
	}
}
