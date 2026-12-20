package config

import "testing"

// TestTrustScope 仅允许已授权的应用、群、对端和受监督处理模式。
func TestTrustScope(t *testing.T) {
	c := Config{Mode: ModeFull, Listening: true, Processing: Processing{Enabled: true, RuntimeMode: "approval-required"}, Trusted: []Trust{{"app", "chat", "peer"}}}
	if !c.Trusts("app", "chat", "peer") || c.Trusts("another", "chat", "peer") || c.Trusts("app", "other", "peer") || c.Trusts("app", "chat", "unknown") {
		t.Fatal("信任范围错误")
	}
	c.Processing.RuntimeMode = "full-access"
	if c.Trusts("app", "chat", "peer") {
		t.Fatal("切换权限后信任仍生效")
	}
}
