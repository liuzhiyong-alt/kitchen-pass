package gui

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
)

// memberImportPlan 按身份分别列出本次新增、已有和群机器人，不推断人与机器人的对应关系。
type memberImportPlan struct {
	AddedCount   int             `json:"added_count"`
	SkippedCount int             `json:"skipped_count"`
	BotCount     int             `json:"bot_count"`
	Users        int             `json:"user_count"`
	Selected     int             `json:"selected_count"`
	Added        []feishu.Member `json:"added"`
	Skipped      []feishu.Member `json:"skipped_existing"`
	Bots         []feishu.Member `json:"bots"`
}

var groupOpenID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,256}$`)

// importRevision 将预览绑定到应用、团队、补丁和完整群名单，忽略分页顺序变化。
func (a Agent) importRevision(ctx context.Context, app string, team config.FeishuConfig, p mcpserver.AgentPatch) ([]feishu.Member, string, error) {
	request := *p.ImportMembers
	members, err := a.groupMembers(ctx, app, request.ChatID)
	if err != nil {
		return nil, "", err
	}
	slices.SortFunc(members, func(x, y feishu.Member) int { return strings.Compare(x.ID, y.ID) })
	request.Revision = ""
	p.ImportMembers = &request
	data, err := json.Marshal([]any{app, team, p, members})
	if err != nil {
		return nil, "", err
	}
	return members, fmt.Sprintf("%x", sha256.Sum256(data)), nil
}

// prepareImport 仅向独立配置副本追加人类，回传的补丁不含生成的本地成员 ID。
func (a Agent) prepareImport(ctx context.Context, app string, before, next *config.Config, p *mcpserver.AgentPatch, apply bool) (*memberImportPlan, error) {
	request := *p.ImportMembers
	if !enabledGroup(*before, request.ChatID) || !enabledGroup(*next, request.ChatID) || len(p.Members)+len(p.Remove) > 0 {
		return nil, errors.New("请单独导入已启用群的成员，不可同时编辑或删除成员")
	}
	members, rev, err := a.importRevision(ctx, app, before.Feishu, *p)
	if err != nil {
		return nil, err
	}
	if apply && request.Revision != rev {
		return nil, mcpserver.ErrImportChanged
	}
	request.Revision = rev
	p.ImportMembers = &request
	plan, err := planMemberImport(before.Feishu.Colleagues, members, request.UserOpenIDs)
	if err != nil {
		return nil, err
	}
	for _, m := range plan.Added {
		next.Feishu.Colleagues = append(next.Feishu.Colleagues, config.Colleague{ID: memberID(), Name: m.Name, UserOpenID: m.ID})
	}
	return plan, checkIdentities(next.Feishu.Colleagues)
}

// planMemberImport 仅按用户 open_id 选择。指定项缺失、重复或指向机器人时拒绝整批。
func planMemberImport(existing []config.Colleague, members []feishu.Member, ids []string) (*memberImportPlan, error) {
	selected := make(map[string]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	if ids != nil && (len(ids) == 0 || len(ids) != len(selected)) {
		return nil, errors.New("指定身份为空或重复")
	}
	known := make(map[string]bool, len(existing))
	for _, m := range existing {
		known[m.UserOpenID] = true
	}
	plan := &memberImportPlan{Added: []feishu.Member{}, Skipped: []feishu.Member{}, Bots: []feishu.Member{}}
	for i, m := range members {
		// 同一 ID 多次出现可能是分页期间群变动，也可能是人和机器人身份冲突。
		if !groupOpenID.MatchString(m.ID) || i > 0 && members[i-1].ID == m.ID {
			return nil, errors.New("群成员身份无效或重复")
		}
		if m.Type == "app" {
			plan.Bots = append(plan.Bots, m)
			continue
		}
		if m.Type != "user" {
			return nil, errors.New("群成员类型未知")
		}
		plan.Users++
		if ids != nil && !selected[m.ID] {
			continue
		}
		plan.Selected++
		if known[m.ID] {
			plan.Skipped = append(plan.Skipped, m)
			continue
		}
		if strings.TrimSpace(m.Name) == "" || utf8.RuneCountInString(m.Name) > 128 {
			return nil, errors.New("群成员姓名为空或过长")
		}
		plan.Added = append(plan.Added, m)
	}
	if ids != nil && plan.Selected != len(ids) {
		return nil, errors.New("指定身份不属于群内人类")
	}
	plan.AddedCount, plan.SkippedCount, plan.BotCount = len(plan.Added), len(plan.Skipped), len(plan.Bots)
	return plan, nil
}

// summary 原生窗口仅列有限样例，完整名单保留在结构化预览，可按批次核对。
func (plan *memberImportPlan) summary(request *mcpserver.MemberImport) string {
	scope := "整群"
	if request.UserOpenIDs != nil {
		scope = "指定人员"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "从群 %q 导入%s（批次 %.12s）\n群内 %d 人，选中 %d 人，新增 %d 人，跳过已有 %d 人，排除机器人 %d 个。\n", request.ChatID, scope, request.Revision, plan.Users, plan.Selected, plan.AddedCount, plan.SkippedCount, plan.BotCount)
	for i, m := range plan.Added {
		line := fmt.Sprintf("新增 %q (%q)\n", m.Name, m.ID)
		if i >= 6 || b.Len()+len(line) > 1000 {
			fmt.Fprintf(&b, "另有 %d 人未列出，请核对同批次完整预览。\n", len(plan.Added)-i)
			break
		}
		b.WriteString(line)
	}
	return b.String()
}
