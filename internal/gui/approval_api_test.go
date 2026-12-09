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
