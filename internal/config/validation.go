package config

import (
	"fmt"
	"strings"
)

// validate 在加载和保存边界统一拒绝不可运行的配置。
func (c Config) validate() error {
	switch {
	case c.Version != 1:
		return fmt.Errorf("不支持的配置版本: %d", c.Version)
	case c.Mode != ModeFull && c.Mode != ModeMCPOnly:
		return fmt.Errorf("无效的运行模式: %q", c.Mode)
	case c.MCP.Bind != "127.0.0.1" && c.MCP.Bind != "0.0.0.0":
		return fmt.Errorf("无效的 MCP 绑定地址: %q", c.MCP.Bind)
	case c.MCP.Port < 1 || c.MCP.Port > 65535:
		return fmt.Errorf("无效的 MCP 端口: %d", c.MCP.Port)
	case c.Runner.T3Port < 0 || c.Runner.T3Port > 65535:
		return fmt.Errorf("无效的 T3 端口: %d", c.Runner.T3Port)
	case c.Guard.MaxBotTurns < 1 || c.Guard.TimeoutSeconds < 1:
		return fmt.Errorf("护栏轮次和超时必须大于零")
	case c.UI.Theme != "light" && c.UI.Theme != "dark" && c.UI.Theme != "system":
		return fmt.Errorf("无效的主题: %q", c.UI.Theme)
	case c.UI.Navigation != "side" && c.UI.Navigation != "top":
		return fmt.Errorf("无效的导航布局: %q", c.UI.Navigation)
	}
	if c.Processing.Enabled || c.Processing.Handoff {
		if err := c.Processing.Validate(); err != nil {
			return err
		}
	}
	groups := make(map[string]bool)
	for _, group := range c.Feishu.AllowedGroups {
		if strings.TrimSpace(group.ID) == "" || groups[group.ID] {
			return fmt.Errorf("协作群 ID 为空或重复: %q", group.ID)
		}
		groups[group.ID] = true
	}
	colleagues := make(map[string]bool)
	for _, member := range c.Feishu.Colleagues {
		if strings.TrimSpace(member.ID) == "" || colleagues[member.ID] {
			return fmt.Errorf("团队成员 ID 为空或重复: %q", member.ID)
		}
		colleagues[member.ID] = true
	}
	return nil
}
