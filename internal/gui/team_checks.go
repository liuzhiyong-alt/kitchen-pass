package gui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
)

// teamRevision 在预览到提交之间识别团队变更，不把指纹写进共享配置。
func teamRevision(c config.FeishuConfig) string {
	data, _ := json.Marshal(c)
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

// checkIdentities 允许人工补全缺失项，禁止一份 open_id 被绑定到多个身份。
// 重名和职责重复可保留，发送时仍需按唯一标识明确选择。
func checkIdentities(members []config.Colleague) error {
	ids := make(map[string]bool)
	for _, m := range members {
		if strings.TrimSpace(m.Name) == "" {
			return errors.New("请补全成员姓名")
		}
		for _, raw := range []string{m.BotOpenID, m.UserOpenID} {
			if raw == "" {
				continue
			}
			id := strings.TrimSpace(raw)
			if id != raw || ids[id] {
				return errors.New("成员或机器人 ID 重复或含多余空格，请先核对绑定")
			}
			ids[id] = true
		}
	}
	return nil
}

// feishuOperation 只返回可枚举的操作状态，禁止把 SDK 原文或密钥交给界面。
func (a *API) feishuOperation(w http.ResponseWriter, r *http.Request, op func(context.Context) error) {
	if op == nil {
		fail(w, 503, "服务未就绪")
		return
	}
	if err := op(r.Context()); err != nil {
		reason := "service"
		var api *feishu.APIError
		switch {
		case errors.Is(err, feishu.ErrNetwork), errors.Is(err, context.DeadlineExceeded):
			reason = "network"
		case errors.As(err, &api):
			switch {
			// 用户授权与应用授权相互独立，成员同步失败时明确指出缺少的应用权限。
			case api.Code == 99991672 && (api.Operation == "list members" || api.Operation == "list chat bots"):
				reason = "member_permission"
			case api.StatusCode == 401 || api.StatusCode == 0:
				reason = "auth"
			case api.StatusCode == 403 || api.Code == 99991672:
				reason = "permission"
			case api.Operation == "list groups":
				reason = "groups"
			case api.Operation == "list members" || api.Operation == "list chat bots":
				reason = "members"
			}
		}
		JSON(w, 502, map[string]string{"error": "飞书操作失败", "reason": reason})
		return
	}
	a.complete(w, "status.changed")
}
