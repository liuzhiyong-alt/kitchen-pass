package gui

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
)

// ErrUpdateBusy 表示更新安装被实际活跃协作任务阻止。
var ErrUpdateBusy = errors.New("协作任务进行中，请等待任务完成后重新确认安装")

// ErrConfirmationRequired 表示原生确认未完成。
var ErrConfirmationRequired = errors.New("需要在原生窗口确认操作")

// Health 表示已探测的服务状态，不把配置完成误当作在线。
type Health struct {
	FeishuConnected bool   `json:"feishu_connected"`
	T3Ready         bool   `json:"t3_ready"`
	T3Connected     bool   `json:"t3_connected"`
	T3Port          int    `json:"t3_port"`
	T3Detail        string `json:"t3_detail"`
	NoiseCount      int64  `json:"noise_count"`
	Pending         int    `json:"pending"`
	MCPActive       int    `json:"mcp_active"`
	Active          int    `json:"active"`
}

// Operations 将真实外部服务与桌面生命周期连接到 HTTP 接口。
type Operations struct {
	ConfirmTrust       func(context.Context, string) bool
	Discussions        func() any
	StopDiscussion     func(string)
	StopTrusted        func(config.Trust)
	ApproveDiscussion  func(context.Context, string) error
	ApprovalResults    func() any
	RetryApproval      func(string) error
	Running            func() map[string]bool
	Sending            func() map[string]bool
	Offline            bool
	T3                 func() *runner.T3CodeRunner
	SetDone            func(context.Context, string, bool) error
	Health             func() Health
	Recheck            func(context.Context) error
	FeishuTest         func(context.Context) error
	TeamSync           func(context.Context) error
	ConfigChanged      func(context.Context, config.Config, config.Config) error
	CredentialsChanged func()
	MCPStatus          func(context.Context) (mcpserver.Status, error)
	UpdateStatus       func() any
	UpdateAction       func(context.Context, string, bool) error
	Quit               func(context.Context, bool, bool) (func(), error)
	OpenBrowser        func(string) error
	Show               func() bool
	ResetTurns         func(context.Context, string) error
	SetPaused          func(context.Context, string, bool) error
	PendingApprovals   func() any
	DecideApproval     func(string, bool) error
	ConfirmApproval    func(context.Context, string) bool
}

// API 持有管理接口共享的本地状态与外部操作接缝。
type API struct {
	Config   *config.Manager
	Store    *store.Store
	Events   *Events
	Ops      Operations
	MCP      http.Handler
	configMu sync.Mutex
	login    *t3Login
}

// Handler 注册正式五页接口、SSE、MCP 与内嵌资源。
func (a *API) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/topics/{id}/done", a.doneTopic)
	a.processingRoutes(m)
	m.Handle("GET /api/events", a.Events)
	m.HandleFunc("GET /api/overview", a.overview)
	m.HandleFunc("POST /api/listen", a.listen)
	m.HandleFunc("POST /api/health/recheck", a.recheck)
	m.HandleFunc("GET /api/topics", a.topics)
	m.HandleFunc("GET /api/topics/{id}/messages", a.messages)
	m.HandleFunc("POST /api/topics/{id}/reset-turns", a.resetTurns)
	m.HandleFunc("POST /api/topics/{id}/pause", a.pauseTopic)
	m.HandleFunc("GET /api/feishu", a.feishu)
	m.HandleFunc("PUT /api/feishu/credentials", a.credentials)
	m.HandleFunc("POST /api/feishu/test", a.testFeishu)
	m.HandleFunc("PUT /api/feishu/trust", a.trust)
	m.HandleFunc("PUT /api/feishu/groups/{id}", a.group)
	m.HandleFunc("POST /api/feishu/team", a.team)
	m.HandleFunc("DELETE /api/feishu/team/{id}", a.deleteTeam)
	m.HandleFunc("POST /api/feishu/team/sync", a.syncTeam)
	m.HandleFunc("GET /api/feishu/team/export", a.exportTeam)
	m.HandleFunc("POST /api/feishu/team/import", a.importTeam)
	m.HandleFunc("GET /api/mcp/status", a.mcpStatus)
	m.HandleFunc("PUT /api/mcp/config", a.mcpConfig)
	m.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { JSON(w, 200, a.Config.Snapshot()) })
	m.HandleFunc("PUT /api/settings", a.settings)
	m.HandleFunc("GET /api/update/status", a.updateStatus)
	for _, action := range []string{"check", "download", "apply", "dismiss"} {
		m.HandleFunc("POST /api/update/"+action, a.updateAction(action))
	}
	m.HandleFunc("POST /api/app/quit", a.quit)
	m.HandleFunc("POST /api/app/open", a.openPage)
	m.HandleFunc("POST /api/app/show", a.show)
	m.HandleFunc("POST /api/discussions/{id}/stop", a.stopDiscussion)
	m.HandleFunc("GET /api/approvals", a.approvals)
	m.HandleFunc("POST /api/approvals/{id}", a.approve)
	m.HandleFunc("POST /api/approvals/{id}/retry", a.retryApproval)
	if a.MCP != nil {
		for _, method := range []string{"POST", "GET", "DELETE"} {
			m.Handle(method+" /mcp", a.MCP)
		}
	}
	m.Handle("GET /", Assets())
	return LocalOnly(m)
}

// fail 返回统一错误对象，不回显请求密钥或外部原始响应。
func fail(w http.ResponseWriter, status int, message string) {
	JSON(w, status, map[string]string{"error": message})
}

// complete 在成功提交后发出资源失效事件。
func (a *API) complete(w http.ResponseWriter, event string) {
	a.Events.Publish(event)
	JSON(w, 200, map[string]bool{"ok": true})
}

// health 读取当前服务探测状态。
func (a *API) health() Health {
	if a.Ops.Health != nil {
		return a.Ops.Health()
	}
	return Health{}
}

// overview 汇总实际数据库记录和服务健康状态。
func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	c := a.Config.Snapshot()
	h := a.health()
	topics, err := a.Store.ListThreads(r.Context(), store.TopicFilter{})
	if err != nil {
		fail(w, 500, "读取话题失败")
		return
	}
	now := time.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	today, tomorrow := start.UnixMilli(), start.AddDate(0, 0, 1).UnixMilli()
	var count, escalated, measured int
	var sum int64
	for _, t := range topics {
		if t.Status == store.StatusEscalated {
			escalated++
		}
		if t.CreatedAt >= today && t.CreatedAt < tomorrow {
			count++
			if t.LastDurationMS > 0 {
				sum += t.LastDurationMS
				measured++
			}
		}
	}
	var average *int64
	if measured > 0 {
		value := sum / int64(measured)
		average = &value
	}
	var discussions any = []any{}
	if a.Ops.Discussions != nil {
		discussions = a.Ops.Discussions()
	}
	var results any = []any{}
	if a.Ops.ApprovalResults != nil {
		results = a.Ops.ApprovalResults()
	}
	var approvals any = []any{}
	if a.Ops.PendingApprovals != nil {
		approvals = a.Ops.PendingApprovals()
	}
	JSON(w, 200, struct {
		Health
		Mode        string `json:"mode"`
		Listening   bool   `json:"listening"`
		MCPURL      string `json:"mcp_url"`
		TopicsToday int    `json:"topics_today"`
		Average     *int64 `json:"average_duration_ms"`
		Escalated   int    `json:"escalated"`
		Approvals   any    `json:"approvals"`
		Results     any    `json:"approval_results"`
		Discussions any    `json:"discussions"`
	}{h, c.Mode, c.Listening, mcpURL(c.MCP.Port), count, average, escalated, approvals, results, discussions})
}

// mcpURL 返回当前本地客户端连接地址。
func mcpURL(port int) string { return fmt.Sprintf("http://127.0.0.1:%d/mcp", port) }

// recheck 执行真实健康探测，并通知前端刷新。
func (a *API) recheck(w http.ResponseWriter, r *http.Request) {
	a.run(w, r, a.Ops.Recheck, "status.changed")
}

// run 执行注入的外部操作，没有实现时明确报告不可用。
func (a *API) run(w http.ResponseWriter, r *http.Request, op func(context.Context) error, event string) {
	if op == nil {
		fail(w, 503, "该服务尚未就绪")
		return
	}
	if err := op(r.Context()); err != nil {
		fail(w, 502, "服务操作失败，请检查配置和连接状态")
		return
	}
	a.complete(w, event)
}

// topics 提供筛选与排序后的话题列表。
func (a *API) topics(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	status := q.Get("status")
	if !slices.Contains([]string{"", "running", "sending", store.StatusActive, store.StatusDone, store.StatusPaused, store.StatusEscalated, store.StatusError, store.StatusT3Waiting}, status) {
		fail(w, 400, "未知的话题状态")
		return
	}
	result, err := a.Store.ListThreads(r.Context(), store.TopicFilter{Group: q.Get("group"), Q: q.Get("q"), Sort: q.Get("sort"), Dir: q.Get("dir")})
	if err != nil {
		fail(w, 500, "读取话题失败")
		return
	}
	a.projectTopicStates(result)
	filtered := make([]store.ThreadMapping, 0, len(result))
	for _, t := range result {
		if status == "" || t.Status == status {
			filtered = append(filtered, t)
		}
	}
	JSON(w, 200, filtered)
}

// messages 读取指定话题的持久化对话记录。
func (a *API) messages(w http.ResponseWriter, r *http.Request) {
	result, err := a.Store.ListTopicMessages(r.Context(), r.PathValue("id"), 0)
	if err != nil {
		fail(w, 500, "读取消息失败")
		return
	}
	if result == nil {
		result = []store.TopicMessage{}
	}
	JSON(w, 200, result)
}

// resetTurns 恢复话题轮次状态。
func (a *API) resetTurns(w http.ResponseWriter, r *http.Request) {
	op := a.Store.ResetTurns
	if a.Ops.ResetTurns != nil {
		op = a.Ops.ResetTurns
	}
	if err := op(r.Context(), r.PathValue("id")); err != nil {
		fail(w, 404, "话题不存在或无法更新")
		return
	}
	a.complete(w, "topic.updated")
}

// pauseTopic 切换指定话题的暂停状态。
func (a *API) pauseTopic(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, err := a.Store.GetThread(r.Context(), id)
	if err != nil {
		fail(w, 404, "话题不存在")
		return
	}
	op := a.Store.SetPaused
	if a.Ops.SetPaused != nil {
		op = a.Ops.SetPaused
	}
	if err = op(r.Context(), id, t.Status != store.StatusPaused); err != nil {
		fail(w, 500, "话题状态更新失败")
		return
	}
	a.complete(w, "topic.updated")
}

// mcpStatus 返回工具描述及最近 50 条审计记录。
func (a *API) mcpStatus(w http.ResponseWriter, r *http.Request) {
	c := a.Config.Snapshot().MCP
	var tools any = []any{}
	var sessions int
	var logs []store.MCPCallLog
	var err error
	if a.Ops.MCPStatus != nil {
		var status mcpserver.Status
		status, err = a.Ops.MCPStatus(r.Context())
		tools = status.Tools
		sessions = status.Sessions
		logs = status.RecentCalls
	} else {
		logs, err = a.Store.ListMCPCallLogs(r.Context(), 50)
	}
	if err != nil {
		fail(w, 500, "读取 MCP 状态失败")
		return
	}
	if logs == nil {
		logs = []store.MCPCallLog{}
	}
	JSON(w, 200, map[string]any{"bind": c.Bind, "port": c.Port, "url": mcpURL(c.Port), "tools": tools, "sessions": sessions, "logs": logs})
}

// updateStatus 返回真实更新器状态；开发构建没有升级候选。
func (a *API) updateStatus(w http.ResponseWriter, r *http.Request) {
	if a.Ops.UpdateStatus == nil {
		JSON(w, 200, map[string]any{"status": "source", "current_version": "dev", "progress": 0})
		return
	}
	JSON(w, 200, a.Ops.UpdateStatus())
}

// updateAction 路由显式的更新操作。
func (a *API) updateAction(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Force bool `json:"force"`
		}
		if err := Decode(w, r, &body); err != nil {
			fail(w, 400, "无效请求")
			return
		}
		if a.Ops.UpdateAction == nil {
			fail(w, 503, "更新器不可用")
			return
		}
		if err := a.Ops.UpdateAction(r.Context(), action, body.Force); err != nil {
			if errors.Is(err, ErrUpdateBusy) || errors.Is(err, ErrConfirmationRequired) {
				fail(w, 409, err.Error())
				return
			}
			fail(w, 409, "更新操作失败或尚未就绪")
			return
		}
		a.complete(w, "update.changed")
	}
}

// quit 在有实际运行中的任务时要求确认，再交给应用生命周期处理。
func (a *API) quit(w http.ResponseWriter, r *http.Request) {
	// 先完整读取请求体，避免 Windows TCP 在退出时因未读请求内容重置连接。
	if r.ContentLength != 0 {
		var body struct{}
		if Decode(w, r, &body) != nil {
			fail(w, 400, "无效退出请求")
			return
		}
	}
	force := r.URL.Query().Get("force") == "1"
	drain := r.URL.Query().Get("drain") == "1"
	health := a.health()
	if !force && !drain && a.Config.Snapshot().UI.CheckBeforeQuit && (health.Active > 0 || health.Pending > 0 || health.MCPActive > 0) {
		topics, _ := a.Store.ListThreads(r.Context(), store.TopicFilter{Status: store.StatusActive})
		if a.Ops.Running != nil {
			running := a.Ops.Running()
			active := topics[:0]
			for _, topic := range topics {
				if running[topic.FeishuThreadID] {
					topic.Status = "running"
					active = append(active, topic)
				}
			}
			topics = active
		}
		JSON(w, 409, map[string]any{"error": "有协作任务正在处理", "active": topics})
		return
	}
	if a.Ops.Quit == nil {
		fail(w, 503, "退出操作不可用")
		return
	}
	after, err := a.Ops.Quit(r.Context(), force, drain)
	if err != nil {
		fail(w, 409, "退出操作失败")
		return
	}
	if drain {
		a.Events.Publish("app.draining")
	}
	JSON(w, 200, map[string]bool{"ok": true})
	// 确认响应已经交给传输层，再开始关闭监听器与进程。
	_ = http.NewResponseController(w).Flush()
	if after != nil {
		after()
	}
}

// show 唤醒当前桌面窗口。
func (a *API) show(w http.ResponseWriter, r *http.Request) {
	if a.Ops.Show == nil || !a.Ops.Show() {
		fail(w, 503, "桌面窗口不可用")
		return
	}
	JSON(w, 200, map[string]bool{"ok": true})
}

// memberID 给新成员生成稳定的本地唯一标识。
func memberID() string { return rand.Text() }

// doneTopic 接收显式目标状态，避免重复请求反复切换。
func (a *API) doneTopic(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Done *bool `json:"done"`
	}
	if Decode(w, r, &body) != nil || body.Done == nil {
		fail(w, 400, "缺少话题状态")
		return
	}
	op := a.Ops.SetDone
	if op == nil {
		op = a.Store.SetDone
	}
	if err := op(r.Context(), r.PathValue("id"), *body.Done); err != nil {
		fail(w, 409, "无法更新话题")
		return
	}
	a.complete(w, "topic.updated")
}

// projectTopicStates 在列表和 Agent 查询中共用运行时状态，仅覆盖等待回复的话题，待发送审批优先于处理中。
func (a *API) projectTopicStates(topics []store.ThreadMapping) {
	var running, sending map[string]bool
	if a.Ops.Running != nil {
		running = a.Ops.Running()
	}
	if a.Ops.Sending != nil {
		sending = a.Ops.Sending()
	}
	for i, t := range topics {
		if t.Status != store.StatusActive {
			continue
		}
		if sending[t.FeishuThreadID] {
			topics[i].Status = "sending"
		} else if running[t.FeishuThreadID] {
			topics[i].Status = "running"
		}
	}
}
