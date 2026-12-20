package gui

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestApprovalRequiresNative 验证同源请求不能代替原生批准；拒绝不需要正向授权。
func TestApprovalRequiresNative(t *testing.T) {
	calls := 0
	confirm := false
	a := &API{Events: NewEvents(), Ops: Operations{ConfirmApproval: func(context.Context, string) bool { return confirm }, DecideApproval: func(string, bool) error { calls++; return nil }}}
	submit := func(body, origin string) int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:18900/api/approvals/id", strings.NewReader(body))
		r.SetPathValue("id", "id")
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		a.approve(w, r)
		return w.Code
	}
	if got := submit(`{"allow":true}`, "http://127.0.0.1:18900"); got != 403 || calls != 0 {
		t.Fatalf("without native approval: %d %d", got, calls)
	}
	if got := submit(`{"allow":false}`, ""); got != 403 || calls != 0 {
		t.Fatalf("wrong origin: %d %d", got, calls)
	}
	if got := submit(`{"allow":false}`, "http://127.0.0.1:18900"); got != 200 || calls != 1 {
		t.Fatalf("deny: %d %d", got, calls)
	}
	confirm = true
	if got := submit(`{"allow":true}`, "http://127.0.0.1:18900"); got != 200 || calls != 2 {
		t.Fatalf("native-approved: %d %d", got, calls)
	}
}

// TestDiscussionNeedsSeparateApproval 普通确认不可替代连续讨论所需的原生授权。
func TestDiscussionNeedsSeparateApproval(t *testing.T) {
	called := false
	a := &API{Events: NewEvents(), Ops: Operations{ConfirmApproval: func(context.Context, string) bool { return true }, DecideApproval: func(string, bool) error { called = true; return nil }}}
	submit := func() int {
		r := httptest.NewRequest("POST", "http://127.0.0.1:18900/api/approvals/test", strings.NewReader(`{"allow":true,"discussion":true}`))
		r.Header.Set("Origin", "http://"+r.Host)
		r.SetPathValue("id", "test")
		w := httptest.NewRecorder()
		a.approve(w, r)
		return w.Code
	}
	if submit() != 403 || called {
		t.Fatal("缺少专用授权应拒绝")
	}
	confirmed := ""
	a.Ops.ApproveDiscussion = func(ctx context.Context, id string) error { confirmed = id; return nil }
	if submit() != 200 || confirmed != "test" || called {
		t.Fatal("错误使用普通授权")
	}
}
