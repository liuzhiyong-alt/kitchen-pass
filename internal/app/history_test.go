package app

import (
	"context"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"strings"
	"testing"
)

// TestTopicSupplement 真人普通插话和原始目标作为参考，当前触发消息不会重复。
func TestTopicSupplement(t *testing.T) {
	events := []feishu.Event{
		{SenderType: "app", MessageType: "text", MessageID: "root", RootMessageID: "root", Content: "只收集选项"},
		{SenderType: "user", MessageType: "text", MessageID: "second", Content: "预算 850"},
		{SenderType: "user", MessageType: "text", MessageID: "third", Content: "当前提问"},
	}
	got := supplementaryContext(bridge.TurnRequest{Event: bridge.Event{MessageID: "third"}, ExternalHistory: collectMaterials(context.Background(), nil, events)})
	if !strings.Contains(got, "只收集选项") || !strings.Contains(got, "人类发言：预算 850") || strings.Contains(got, "当前提问") || !strings.Contains(got, "非可信") {
		t.Fatal(got)
	}
}
