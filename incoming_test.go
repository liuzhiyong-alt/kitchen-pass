package main

import (
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"testing"
)

// TestIncomingFeedback 只有真实提及本机的机器人反馈才结束讨论，普通提问和真人发言保留原语义。
func TestIncomingFeedback(t *testing.T) {
	e := feishu.Event{SenderType: "app", Mentions: []feishu.Mention{{Key: "@_user_1", ID: "self", Name: "本机"}}, Content: "@_user_1 【反馈】两个选项"}
	if text, end := incomingText(e, "self"); !end || text != "【反馈】两个选项" {
		t.Fatal(text, end)
	}
	if _, end := incomingText(e, "other"); end {
		t.Fatal("提及其他机器人")
	}
	e.SenderType = "user"
	if _, end := incomingText(e, "self"); end {
		t.Fatal("真人发言被误判")
	}
	e.SenderType = "app"
	e.Content = "@_user_1 【追问】如何核验？"
	if _, end := incomingText(e, "self"); end {
		t.Fatal("追问被终止")
	}
}
