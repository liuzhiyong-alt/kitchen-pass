package gui

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
)

// processingRoutes 只在本机管理接口开放配置、预览及手动测试。
func (a *API) processingRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/t3/login", a.loginT3)
	m.HandleFunc("POST /api/credentials/clear", a.clearCredentials)
	m.HandleFunc("GET /t3/callback", a.finishT3)
	m.HandleFunc("GET /api/t3/catalog", a.catalog)
	m.HandleFunc("GET /api/processing", func(w http.ResponseWriter, r *http.Request) {
		cfg := a.Config.Snapshot()
		sec := a.Config.Secrets()
		JSON(w, 200, map[string]any{"processing": cfg.Processing, "prompt": cfg.Guard.SystemPrompt, "default_prompt": config.DefaultSystemPrompt, "app_id": sec.AppID, "t3_saved": sec.T3Token != "", "t3_expires_at": sec.T3ExpiresAt, "data_dir": a.Config.DataDir(), "offline": a.Ops.Offline})
	})
	m.HandleFunc("PUT /api/processing", a.process)
	m.HandleFunc("POST /api/processing/{action}", a.process)
}

// catalog 不回传用户历史或访问凭证。
func (a *API) catalog(w http.ResponseWriter, r *http.Request) {
	if a.Ops.Offline || a.Ops.T3 == nil {
		fail(w, 409, "离线模式，可编辑提示词和预览消息")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	t3, query := a.Ops.T3(), r.URL.Query()
	var cat runner.Catalog
	var err error
	// 旧调用者仍可一次读取全量目录，编辑器分别请求互不依赖的部分。
	switch query.Get("part") {
	case "models":
		cat, err = t3.CatalogModels(ctx)
	case "targets":
		cat, err = t3.CatalogTargets(ctx, query.Get("project"))
	default:
		cat, err = t3.Catalog(ctx, query.Get("project"))
	}
	if err != nil {
		fail(w, 502, err.Error())
		return
	}
	JSON(w, 200, cat)
}

// validateTarget 保存和测试前重新核对真实选项，防止过期列表静默改变会话。
func validateTarget(ctx context.Context, t3 *runner.T3CodeRunner, p config.Processing) error {
	if err := p.Validate(); err != nil {
		return err
	}
	cat, err := t3.CatalogTargets(ctx, p.ProjectID)
	if err != nil {
		return err
	}
	if p.Fixed() {
		if !slices.ContainsFunc(cat.Threads, func(t runner.CatalogItem) bool {
			return t.ID == p.ThreadID && t.RuntimeMode == p.RuntimeMode && t.RuntimeMode != ""
		}) {
			return errors.New("会话或权限已变更，请刷新后重新选择")
		}
		return nil
	}
	if p.Workspace == "existing_worktree" && !slices.ContainsFunc(cat.Worktrees, func(t runner.CatalogItem) bool { return t.ID == p.Worktree }) {
		return errors.New("工作副本不可用")
	}
	if p.Model == "" {
		return nil
	}
	// 显式模型必须重新核对提供商与模型，不能静默改成项目默认值。
	models, err := t3.CatalogModels(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(models.Models, func(m runner.CatalogItem) bool { return m.ID == p.Model && m.Provider == p.Provider }) {
		return errors.New("模型不可用")
	}
	return nil
}

// process 预览和测试共用模板，测试仅运行一次 T3，不接触飞书和正式话题映射。
func (a *API) process(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Processing config.Processing `json:"processing"`
		Prompt     string            `json:"prompt"`
		Message    string            `json:"message"`
		AppID      string            `json:"app_id"`
		Confirmed  bool              `json:"confirmed"`
	}
	if Decode(w, r, &body) != nil {
		fail(w, 400, "消息处理配置无效")
		return
	}
	p := body.Processing
	// 只从本次启用确认推导外发权限，不沿用客户端携带的历史值。
	p.AutoReplyConfirmed = p.Enabled && body.Confirmed
	action := r.PathValue("action")
	prompt := runner.RenderPrompt(body.Prompt, body.Message, "本机用户", "本机测试", "测试消息", "", time.Now().Format("2006-01-02 15:04"))
	if action == "preview" {
		JSON(w, 200, map[string]string{"content": prompt})
		return
	}
	if action != "" && action != "test" {
		fail(w, 404, "未知操作")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(a.Config.Snapshot().Guard.TimeoutSeconds)*time.Second)
	defer cancel()
	if action == "test" || p.Enabled {
		if a.Ops.Offline || a.Ops.T3 == nil {
			fail(w, 409, "离线模式下不能调用 T3")
			return
		}
		if !body.Confirmed {
			fail(w, 409, "请先确认目标及执行权限")
			return
		}
		target := a.Ops.T3()
		if err := validateTarget(ctx, target, p); err != nil {
			fail(w, 409, err.Error())
			return
		}
		if action == "test" {
			if strings.TrimSpace(body.Message) == "" {
				fail(w, 400, "请填写测试消息")
				return
			}
			req := runner.TargetRequest(p, "")
			req.Prompt, req.Title, req.RequestID = prompt, "Kitchen Pass 本机测试", "test:"+rand.Text()
			res, err := target.RunTurn(ctx, req)
			if err != nil {
				fail(w, 502, err.Error())
				return
			}
			JSON(w, 200, map[string]string{"content": res.Content, "thread_id": res.ThreadID, "run_id": res.RunID})
			return
		}
	}
	a.configMu.Lock()
	defer a.configMu.Unlock()
	if a.Config.Secrets().AppID != body.AppID {
		fail(w, 409, "飞书应用已变化，请重新打开")
		return
	}
	before := a.Config.Snapshot()
	err := a.Config.Update(func(c *config.Config) error {
		c.Processing = p
		c.Guard.SystemPrompt = body.Prompt
		return nil
	})
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	if a.Ops.StopDiscussion != nil && (before.Processing != p || before.Guard.SystemPrompt != body.Prompt) {
		a.Ops.StopDiscussion("")
	}
	a.complete(w, "status.changed")
}
