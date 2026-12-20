package config

import "slices"

// Trust 只保存在本机配置，团队导入、导出和飞书消息均不能授予信任。
type Trust struct {
	App  string `json:"app"`
	Chat string `json:"chat"`
	Peer string `json:"peer"`
}

// Trusts 要求当前 T3 目标仍受监督且协作身份有效。更高执行权限保留逐条确认。
func (c Config) Trusts(app, chat, peer string) bool {
	return c.Mode == ModeFull && c.Listening && c.Processing.Enabled && c.Processing.RuntimeMode == "approval-required" && app != "" && chat != "" && peer != "" && peer != c.Feishu.BotOpenID && slices.Contains(c.Trusted, Trust{app, chat, peer})
}
