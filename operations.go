package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/autostart"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
)

// updateConfig 转换应用配置为更新器的公开类型。
func updateConfig(c config.UpdateConfig) update.Config {
	return update.Config{AutoCheck: c.AutoCheck, AutoDownload: c.AutoDownload, AutoRestart: c.AutoRestart, MirrorPrefix: c.MirrorPrefix, CustomFeedURL: c.CustomFeedURL}
}

// updateStatus 只影响展示，任务完成恢复待安装，绝不因空闲而自动重启。
func updateStatus(candidate update.Status, busy bool) update.Status {
	if candidate.State == "ready" && busy {
		candidate.State = "waiting"
	}
	return candidate
}

// makeOperations 连接 API、后台服务及实际状态；没有凭证或离线时不伪报成功。
func makeOperations(ctx context.Context, cancel context.CancelFunc, opts startOptions, services *app.Services, updates *update.Manager, host *app.HTTPHost, engine *bridge.Bridge, approvals *app.Approvals, calls *mcpRequests) gui.Operations {
	busy := func() bool {
		return approvals.ActiveRetries() > 0 || engine.ActiveCount() > 0 || calls.count() > 0 || len(approvals.List()) > 0
	}
	return gui.Operations{
		Sending: func() map[string]bool {
			ids := map[string]bool{}
			for _, draft := range approvals.List() {
				if draft.ThreadID != "" {
					ids[draft.ThreadID] = true
				}
			}
			return ids
		}, Running: engine.Running, T3: services.Runner, SetDone: func(ctx context.Context, id string, value bool) error {
			if value {
				approvals.StopTopic(id)
			}
			return engine.SetDone(ctx, id, value)
		}, Offline: opts.offline,
		Health: func() gui.Health {
			h := services.Health()
			h.NoiseCount = int64(engine.NoiseCount())
			h.Active = engine.ActiveCount() + approvals.ActiveRetries()
			h.Pending = len(approvals.List())
			h.MCPActive = calls.count()
			return h
		},
		Recheck: services.Recheck, FeishuTest: services.TestFeishu, TeamSync: services.SyncTeam, CredentialsChanged: func() { approvals.StopDiscussion(""); services.Restart() },
		ConfigChanged: func(_ context.Context, old, next config.Config) error {
			if next.Update.AutoRestart {
				return errors.New("更新安装需要本机确认")
			}
			if old.MCP.Port != next.MCP.Port {
				if _, err := host.Listen(next.MCP.Port); err != nil {
					return err
				}
			}
			if old.Update != next.Update {
				if err := updates.SetConfig(updateConfig(next.Update)); err != nil {
					return err
				}
			}
			if old.UI.AutoStart != next.UI.AutoStart {
				if opts.offline || opts.headless {
					_ = updates.SetConfig(updateConfig(old.Update))
					return errors.New("当前模式不支持开机自启")
				}
				if err := autostart.SetEnabled(next.UI.AutoStart); err != nil {
					_ = updates.SetConfig(updateConfig(old.Update))
					return err
				}
			}
			if old.Mode != next.Mode || old.Listening != next.Listening || old.Processing != next.Processing || old.Guard != next.Guard || old.Runner != next.Runner || !reflect.DeepEqual(old.Feishu, next.Feishu) {
				approvals.StopDiscussion("")
			}
			if old.Mode != next.Mode || old.Listening != next.Listening || old.Feishu.BotOpenID != next.Feishu.BotOpenID {
				services.Restart()
			}
			if old.Runner != next.Runner {
				go services.Recheck(ctx)
			}
			return nil
		},
		UpdateStatus: func() any { return updateStatus(updates.Status(), busy()) },
		UpdateAction: func(requestCtx context.Context, action string, _ bool) error {
			if opts.offline {
				return errors.New("离线模式")
			}
			switch action {
			case "check":
				return updates.Check(requestCtx)
			case "download":
				return updates.Download(requestCtx)
			case "dismiss":
				return updates.Dismiss()
			case "apply":
				if busy() {
					return gui.ErrUpdateBusy
				}
				candidate := updates.Status()
				if candidate.State != "ready" || opts.headless || !desktop.ConfirmAction(requestCtx, "安装更新", fmt.Sprintf("安装版本 %s 并重新启动 Kitchen Pass？", candidate.NewVersion), "安装并重启") {
					return gui.ErrConfirmationRequired
				}
				if current := updates.Status(); current.NewVersion != candidate.NewVersion || current.State != "ready" {
					return errors.New("待安装版本已变化")
				}
				if busy() {
					return gui.ErrUpdateBusy
				}
				return updates.ApplyApproved(requestCtx, candidate, func() error {
					exe, err := os.Executable()
					if err != nil {
						return err
					}
					cmd := exec.Command(exe, "--data-dir", opts.dir, "--wait-instance")
					if err := cmd.Start(); err != nil {
						return err
					}
					_ = cmd.Process.Release()
					cancel()
					return nil
				})
			}
			return errors.New("未知更新操作")
		},
		Quit: func(_ context.Context, force, drain bool) (func(), error) {
			return func() {
				if drain && !force {
					calls.stopAccepting()
					go func() {
						services.Stop()
						approvals.DrainRetries()
						_ = engine.WaitIdle(ctx)
						calls.running.Wait()
						cancel()
					}()
				} else {
					cancel()
				}
			}, nil
		},
		Show: func() bool { return desktop.Show() }, ResetTurns: engine.ResetTurns, SetPaused: func(ctx context.Context, id string, value bool) error {
			if value {
				approvals.StopTopic(id)
			}
			return engine.SetPaused(ctx, id, value)
		},
	}
}

// desktopHooks 让托盘与 REST 管理面共用同一份持久配置和生命周期。
func desktopHooks(ctx context.Context, cancel context.CancelFunc, cfg *config.Manager, api *gui.API, host *app.HTTPHost) desktop.Hooks {
	return desktop.Hooks{PauseOrResume: func() {
		if cfg.Snapshot().Mode == config.ModeFull {
			go func() { _ = api.ToggleListening(ctx) }()
		}
	}, CopyMCP: func() string { return host.URL() + "/mcp" }, CheckUpdate: func() {
		go func() {
			checkCtx, stop := context.WithTimeout(ctx, 30*time.Second)
			defer stop()
			_ = api.Ops.UpdateAction(checkCtx, "check", false)
		}()
	}, Quit: func() bool {
		h := api.Ops.Health()
		if cfg.Snapshot().UI.CheckBeforeQuit && (h.Active > 0 || h.Pending > 0 || h.MCPActive > 0) {
			api.Events.Publish("app.quit.confirm")
			return false
		}
		cancel()
		return true
	}, Status: func() desktop.Status {
		h := api.Ops.Health()
		c := cfg.Snapshot()
		// 只有托盘需要待拍板计数，避免每次读取健康信息都扫描话题。
		topics, err := api.Store.ListThreads(ctx, store.TopicFilter{Status: store.StatusEscalated})
		return trayStatus(c, h, len(topics), err)
	}, Shutdown: cancel}
}

// trayStatus 将偏好、实际连接和需要人工处理的任务合并为托盘摘要。
func trayStatus(c config.Config, h gui.Health, escalated int, err error) desktop.Status {
	only := c.Mode == config.ModeMCPOnly
	listening := !only && c.Listening
	summary := "飞书未连接"
	switch {
	case only:
		summary = "仅发起模式"
	case !listening:
		summary = "已暂停监听"
	case h.FeishuConnected:
		summary = "飞书已连接"
	}
	if h.Pending > 0 {
		summary += fmt.Sprintf(" · %d 待审批", h.Pending)
	}
	if err != nil {
		summary += " · 话题读取失败"
	} else if escalated > 0 {
		summary += fmt.Sprintf(" · %d 待拍板", escalated)
	}
	if !only && !h.T3Connected && h.T3Detail != "" {
		summary += " · T3 未连接"
	}
	return desktop.Status{MCPOnly: only, Listening: listening, Connected: h.FeishuConnected, Summary: summary, Tooltip: fmt.Sprintf("%s · %d 个话题进行中 · %d 个 MCP 请求", summary, h.Active, h.MCPActive), Version: version}
}

// mcpRequests 记录完整请求生命周期，审批通过后仍须等实际发送和审计完成。
type mcpRequests struct {
	next     http.Handler
	mu       sync.Mutex
	draining bool
	active   int
	running  sync.WaitGroup
}

// ServeHTTP 与退出检查串行登记请求，保证等待开始后不再新增任务。
func (m *mcpRequests) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	if m.draining {
		m.mu.Unlock()
		http.Error(w, "正在退出", http.StatusServiceUnavailable)
		return
	}
	m.active++
	m.running.Add(1)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.active--
		m.mu.Unlock()
		m.running.Done()
	}()
	m.next.ServeHTTP(w, r)
}

// count 获取正在处理的请求数，不包括空闲 MCP 会话。
func (m *mcpRequests) count() int { m.mu.Lock(); defer m.mu.Unlock(); return m.active }

// stopAccepting 在等待退出前关闭新请求入口。
func (m *mcpRequests) stopAccepting() { m.mu.Lock(); defer m.mu.Unlock(); m.draining = true }
