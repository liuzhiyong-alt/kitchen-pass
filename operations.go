package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/autostart"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
)

// updateConfig 转换应用配置为更新器的公开类型。
func updateConfig(c config.UpdateConfig) update.Config {
	return update.Config{AutoCheck: c.AutoCheck, AutoDownload: c.AutoDownload, AutoRestart: c.AutoRestart, MirrorPrefix: c.MirrorPrefix, CustomFeedURL: c.CustomFeedURL}
}

// makeOperations 连接 API、后台服务及实际状态；没有凭证或离线时不伪报成功。
func makeOperations(ctx context.Context, cancel context.CancelFunc, opts startOptions, services *app.Services, updates *update.Manager, host *app.HTTPHost, engine *bridge.Bridge) gui.Operations {
	return gui.Operations{
		Health: func() gui.Health {
			h := services.Health()
			h.NoiseCount = int64(engine.NoiseCount())
			h.Active = engine.ActiveCount()
			return h
		},
		Recheck: services.Recheck, FeishuTest: services.TestFeishu, TeamSync: services.SyncTeam, CredentialsChanged: services.Restart,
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
			if old.Mode != next.Mode || old.Listening != next.Listening || old.Feishu.BotOpenID != next.Feishu.BotOpenID {
				services.Restart()
			}
			if old.Runner != next.Runner {
				go services.Recheck(ctx)
			}
			return nil
		},
		UpdateStatus: func() any { return updates.Status() },
		UpdateAction: func(requestCtx context.Context, action string, force bool) error {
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
				if !force && engine.ActiveCount() > 0 {
					return gui.ErrUpdateBusy
				}
				candidate := updates.Status()
				if candidate.State != "ready" || opts.headless || !desktop.ConfirmAction(requestCtx, "安装更新", fmt.Sprintf("安装版本 %s 并重新启动 Kitchen Pass？", candidate.NewVersion), "安装并重启") {
					return gui.ErrConfirmationRequired
				}
				if current := updates.Status(); current.NewVersion != candidate.NewVersion || current.State != "ready" {
					return errors.New("待安装版本已变化")
				}
				if !force && engine.ActiveCount() > 0 {
					return gui.ErrUpdateBusy
				}
				return updates.Apply(requestCtx, true, func() error {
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
					go func() { services.Stop(); _ = engine.WaitIdle(ctx); cancel() }()
				} else {
					cancel()
				}
			}, nil
		},
		Show: func() bool { return desktop.Show() }, ResetTurns: engine.ResetTurns, SetPaused: engine.SetPaused,
	}
}

// desktopHooks 让托盘与 REST 管理面共用同一份持久配置和生命周期。
func desktopHooks(ctx context.Context, cancel context.CancelFunc, cfg *config.Manager, api *gui.API, host *app.HTTPHost) desktop.Hooks {
	return desktop.Hooks{PauseOrResume: func() {
		go func() { _ = api.ToggleListening(ctx) }()
	}, CopyMCP: func() string { return host.URL() + "/mcp" }, CheckUpdate: func() {
		go func() {
			checkCtx, stop := context.WithTimeout(ctx, 30*time.Second)
			defer stop()
			_ = api.Ops.UpdateAction(checkCtx, "check", false)
		}()
	}, Quit: func() bool {
		if cfg.Snapshot().UI.CheckBeforeQuit && api.Ops.Health().Active > 0 {
			api.Events.Publish("app.quit.confirm")
			return false
		}
		cancel()
		return true
	}, Status: func() desktop.Status {
		h := api.Ops.Health()
		c := cfg.Snapshot()
		listening := c.Mode == config.ModeFull && c.Listening
		summary := "未连接"
		if !listening {
			summary = "已暂停"
		} else if h.FeishuConnected {
			summary = "已连接"
		}
		return desktop.Status{Listening: listening, Connected: h.FeishuConnected, Summary: summary, Tooltip: fmt.Sprintf("飞书%s · %d 个话题进行中", summary, h.Active), Version: version}
	}, Shutdown: cancel}
}
