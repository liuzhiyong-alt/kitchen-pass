package gui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// applyConfig 串行保存配置，并应用运行时变化；失败时恢复原配置。
func (a *API) applyConfig(ctx context.Context, change func(*config.Config) error) (bool, int, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	return a.applyConfigLocked(ctx, change)
}

// applyConfigLocked 要求调用者持有配置锁，让身份核对与保存共用同一事务。
func (a *API) applyConfigLocked(ctx context.Context, change func(*config.Config) error) (bool, int, error) {
	old := a.Config.Snapshot()
	if err := a.Config.Update(change); err != nil {
		return false, 400, err
	}
	next := a.Config.Snapshot()
	if a.Ops.ConfigChanged != nil {
		if err := a.Ops.ConfigChanged(ctx, old, next); err != nil {
			if restore := a.Config.Update(func(c *config.Config) error { *c = old; return nil }); restore != nil {
				return false, 500, errors.New("配置应用失败且恢复失败")
			}
			return false, 409, errors.New("无法应用新配置，已恢复原设置")
		}
	}
	a.Events.Publish("status.changed")
	return old.MCP.Port != next.MCP.Port, 200, nil
}

// changeConfig 将统一的配置提交结果转换为 HTTP 响应。
func (a *API) changeConfig(w http.ResponseWriter, r *http.Request, change func(*config.Config) error) {
	rebound, status, err := a.applyConfig(r.Context(), change)
	if err != nil {
		fail(w, status, err.Error())
		return
	}
	JSON(w, 200, map[string]bool{"ok": true, "rebound": rebound})
}

// ToggleListening 供原生托盘使用与 HTTP 同一个配置事务入口。
func (a *API) ToggleListening(ctx context.Context) error {
	_, _, err := a.applyConfig(ctx, func(c *config.Config) error {
		if c.Mode == config.ModeMCPOnly {
			return errors.New("仅发起模式不支持监听")
		} else {
			c.Listening = !c.Listening
		}
		return nil
	})
	return err
}

// listen 保存监听开关或运行模式。
func (a *API) listen(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		Mode      *string `json:"mode"`
		Listening *bool   `json:"listening"`
	}
	if Decode(w, r, &patch) != nil {
		fail(w, 400, "无效请求")
		return
	}
	a.changeConfig(w, r, func(c *config.Config) error {
		if patch.Mode != nil {
			c.Mode = *patch.Mode
		}
		if patch.Listening != nil {
			if c.Mode == config.ModeMCPOnly && *patch.Listening {
				return errors.New("仅发起模式不支持监听")
			}
			c.Listening = *patch.Listening
		}
		return nil
	})
}

// settings 支持嵌套配置补丁，保留未提交字段。禁止通过该接口绕开专用凭证及监听配置检查。
func (a *API) settings(w http.ResponseWriter, r *http.Request) {
	var patch struct {
		Runner json.RawMessage `json:"runner"`
		Guard  json.RawMessage `json:"guard"`
		UI     json.RawMessage `json:"ui"`
		Update json.RawMessage `json:"update"`
	}
	if Decode(w, r, &patch) != nil {
		fail(w, 400, "无效设置")
		return
	}
	a.changeConfig(w, r, func(c *config.Config) error {
		for _, p := range []struct {
			raw  json.RawMessage
			dest any
		}{{patch.Runner, &c.Runner}, {patch.Guard, &c.Guard}, {patch.UI, &c.UI}, {patch.Update, &c.Update}} {
			if len(p.raw) > 0 {
				d := json.NewDecoder(strings.NewReader(string(p.raw)))
				d.DisallowUnknownFields()
				if err := d.Decode(p.dest); err != nil {
					return errors.New("无效设置字段")
				}
			}
		}
		return nil
	})
}

// mcpConfig 修改本地端口；未提供认证时拒绝局域网绑定。
func (a *API) mcpConfig(w http.ResponseWriter, r *http.Request) {
	var c config.MCPConfig
	if Decode(w, r, &c) != nil {
		fail(w, 400, "无效监听配置")
		return
	}
	if c.Bind != "127.0.0.1" {
		fail(w, 403, "当前版本仅允许本机访问")
		return
	}
	if a.Ops.ConfigChanged == nil && c != a.Config.Snapshot().MCP {
		fail(w, 409, "当前运行环境不支持更改端口")
		return
	}
	a.changeConfig(w, r, func(v *config.Config) error { v.MCP = c; return nil })
}

// feishu 返回脱敏配置。密钥字段始终不进入 HTTP 响应。
func (a *API) feishu(w http.ResponseWriter, r *http.Request) {
	cfg := a.Config.Snapshot()
	c := cfg.Feishu
	s := a.Config.Secrets()
	JSON(w, 200, struct {
		config.FeishuConfig
		Trusted   []config.Trust `json:"trusted"`
		AppID     string         `json:"app_id"`
		Revision  string         `json:"team_revision"`
		HasSecret bool           `json:"has_secret"`
	}{c, cfg.Trusted, s.AppID, teamRevision(c), s.AppSecret != ""})
}

// credentials 更新个人应用凭证；更换应用时必须重新输入对应密钥。
func (a *API) credentials(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AppID     string  `json:"app_id"`
		AppSecret *string `json:"app_secret"`
		BotName   string  `json:"bot_name"`
	}
	if Decode(w, r, &body) != nil || strings.TrimSpace(body.AppID) == "" {
		fail(w, 400, "无效应用凭证")
		return
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	s := a.Config.Secrets()
	old := s
	if body.AppID != old.AppID {
		if body.AppSecret == nil || strings.TrimSpace(*body.AppSecret) == "" {
			fail(w, 400, "更换应用时需要填写 App Secret")
			return
		}
		s = config.Secrets{AppID: body.AppID, T3Token: old.T3Token, T3ExpiresAt: old.T3ExpiresAt, T3Origin: old.T3Origin}
	}
	if body.AppSecret != nil && strings.TrimSpace(*body.AppSecret) != "" {
		s.AppSecret = *body.AppSecret
	}
	if strings.TrimSpace(s.AppSecret) == "" {
		fail(w, 400, "App Secret 不能为空")
		return
	}
	if err := a.Config.SaveSecrets(s); err != nil {
		fail(w, 500, "保存凭证失败")
		return
	}
	if err := a.Config.Update(func(c *config.Config) error {
		c.Feishu.BotName = body.BotName
		if old.AppID != s.AppID {
			c.Feishu.BotOpenID = ""
			// 首次绑定保留本机草稿，真正换应用时不得沿用旧目标。
			c.Processing.Enabled = false
			if old.AppID != "" {
				c.Processing = config.Processing{Strategy: "topic", Workspace: "root"}
				c.Guard.SystemPrompt = config.DefaultSystemPrompt
			}
		}
		return nil
	}); err != nil {
		_ = a.Config.SaveSecrets(old)
		fail(w, 500, "保存应用配置失败")
		return
	}
	if a.Ops.CredentialsChanged != nil {
		a.Ops.CredentialsChanged()
	}
	a.complete(w, "status.changed")
}

// testFeishu 调用真实飞书连通性验证器。
func (a *API) testFeishu(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.feishuOperation(w, r, a.Ops.FeishuTest)
}

// group 修改已发现协作群的白名单开关。
func (a *API) group(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if Decode(w, r, &body) != nil || body.Enabled == nil {
		fail(w, 400, "无效群设置")
		return
	}
	a.changeConfig(w, r, func(c *config.Config) error {
		for i := range c.Feishu.AllowedGroups {
			if c.Feishu.AllowedGroups[i].ID == r.PathValue("id") {
				c.Feishu.AllowedGroups[i].Enabled = *body.Enabled
				return nil
			}
		}
		return errors.New("未找到协作群")
	})
}

// team 新增或编辑一个团队成员，不允许空名称或未知成员 ID。
func (a *API) team(w http.ResponseWriter, r *http.Request) {
	var body struct {
		config.Colleague
		PairID   string `json:"pair_id"`
		Revision string `json:"team_revision"`
	}
	if Decode(w, r, &body) != nil || strings.TrimSpace(body.Name) == "" {
		fail(w, 400, "无效团队成员")
		return
	}
	a.changeConfig(w, r, func(c *config.Config) error {
		member := body.Colleague
		if body.Revision != "" && body.Revision != teamRevision(c.Feishu) {
			return errors.New("团队已更新，请重新打开成员资料")
		}
		if body.PairID != "" {
			if body.Revision == "" || member.UserOpenID == "" || member.BotOpenID == "" {
				return errors.New("请核对用户和机器人身份")
			}
			// 只合并用户亲自选中的、尚未配对的同步记录。
			found := false
			for i, m := range c.Feishu.Colleagues {
				if m.ID != body.PairID || m.ID == member.ID || m.UserOpenID != "" || m.BotOpenID != member.BotOpenID || len(m.Aliases) > 0 {
					continue
				}
				c.Feishu.Colleagues = append(c.Feishu.Colleagues[:i], c.Feishu.Colleagues[i+1:]...)
				found = true
				break
			}
			if !found {
				return errors.New("该机器人不可合并，请刷新后核对")
			}
		}
		if member.ID == "" {
			member.ID = memberID()
			c.Feishu.Colleagues = append(c.Feishu.Colleagues, member)
			return checkIdentities(c.Feishu.Colleagues)
		}
		for i := range c.Feishu.Colleagues {
			if c.Feishu.Colleagues[i].ID == member.ID {
				c.Feishu.Colleagues[i] = member
				return checkIdentities(c.Feishu.Colleagues)
			}
		}
		return errors.New("未找到团队成员")
	})
}

// deleteTeam 删除指定团队成员映射。
func (a *API) deleteTeam(w http.ResponseWriter, r *http.Request) {
	a.changeConfig(w, r, func(c *config.Config) error {
		for i, m := range c.Feishu.Colleagues {
			if m.ID == r.PathValue("id") {
				c.Feishu.Colleagues = append(c.Feishu.Colleagues[:i], c.Feishu.Colleagues[i+1:]...)
				return nil
			}
		}
		return errors.New("未找到团队成员")
	})
}

// syncTeam 从已允许的飞书协作群获取成员。
func (a *API) syncTeam(w http.ResponseWriter, r *http.Request) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	a.feishuOperation(w, r, a.Ops.TeamSync)
}

// exportTeam 只导出团队配置的公开结构。
func (a *API) exportTeam(w http.ResponseWriter, r *http.Request) {
	data, err := a.Config.ExportTeam()
	if err != nil {
		fail(w, 500, "导出团队配置失败")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(data)
}

// importTeam 仅接受脱敏团队结构，其他字段被拒绝。
func (a *API) importTeam(w http.ResponseWriter, r *http.Request) {
	var team struct {
		config.TeamConfig
		Revision string `json:"team_revision"`
	}
	if Decode(w, r, &team) != nil || team.AllowedGroups == nil || team.Colleagues == nil {
		fail(w, 400, "无效团队配置")
		return
	}
	a.changeConfig(w, r, func(c *config.Config) error {
		if team.Revision != "" && team.Revision != teamRevision(c.Feishu) {
			return errors.New("团队配置已变化，请重新导入预览")
		}
		if err := checkIdentities(team.Colleagues); err != nil {
			return err
		}
		c.Feishu.AllowedGroups = team.AllowedGroups
		c.Feishu.Colleagues = team.Colleagues
		return nil
	})
}
