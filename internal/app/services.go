package app

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/runner"
)

// Services 管理飞书连接与 T3 真实健康状态。生命周期与配置读取分开，避免重连互相抢占。
type Services struct {
	fixedTurn        chan struct{}
	cfg              *config.Manager
	events           *gui.Events
	ctx              context.Context
	offline          bool
	mu               sync.RWMutex
	health           gui.Health
	lifecycle        sync.Mutex
	cancel           context.CancelFunc
	done             chan struct{}
	OnEvent          func(context.Context, feishu.Event) error
	OnConnectionLost func()
}

// NewServices 创建外部连接管理器，不立即建立网络连接。
func NewServices(ctx context.Context, cfg *config.Manager, events *gui.Events, offline bool) *Services {
	return &Services{fixedTurn: make(chan struct{}, 1), cfg: cfg, events: events, ctx: ctx, offline: offline}
}

// Health 返回最新健康检查快照。
func (s *Services) Health() gui.Health { s.mu.RLock(); defer s.mu.RUnlock(); return s.health }

// Client 根据当前个人应用凭证创建客户端。离线验收环境绝不访问平台。
func (s *Services) Client() (*feishu.Client, error) { return s.ClientForApp("") }

// ClientForApp 确保发送使用授权时相同的应用身份；不在离线验收模式访问平台。
func (s *Services) ClientForApp(expectedApp string) (*feishu.Client, error) {
	if s.offline {
		return nil, errors.New("离线模式")
	}
	v := s.cfg.Secrets()
	if expectedApp != "" && v.AppID != expectedApp {
		return nil, errors.New("飞书应用身份已变化")
	}
	return feishu.New(feishu.Config{AppID: v.AppID, AppSecret: v.AppSecret})
}

// Runner 返回配置对应的 T3 探测器。
func (s *Services) Runner() *runner.T3CodeRunner {
	r := s.cfg.Snapshot().Runner
	opts := runner.T3Options{Origin: r.T3Origin, Port: r.T3Port, BearerToken: os.Getenv("KITCHEN_PASS_T3_MCP_TOKEN")}
	if opts.BearerToken == "" {
		sec := s.cfg.Secrets()
		if origin, err := runner.LocalOrigin(opts); err == nil && origin == sec.T3Origin {
			opts.Origin = origin
			opts.BearerToken = sec.T3Token
		}
	}
	return runner.NewT3CodeRunner(opts)
}

// Recheck 重新探测本机 MCP 服务，区分连通与会话工具可用性。
func (s *Services) Recheck(ctx context.Context) error {
	if s.offline {
		return errors.New("离线模式")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	h := s.Runner().HealthCheck(ctx)
	s.mu.Lock()
	s.health.T3Ready = h.Available && h.ExecutionBlocked == ""
	s.health.T3Connected = h.Available
	s.health.T3Port = h.Port
	s.health.T3Detail = h.ExecutionBlocked
	if !h.Available && h.Error != "" {
		s.health.T3Detail = h.Error
	}
	s.mu.Unlock()
	s.events.Publish("status.changed")
	return nil
}

// TestFeishu 验证应用凭证并保存 Bot 身份及平台实际返回的群，保留原有白名单开关。
func (s *Services) TestFeishu(ctx context.Context) error {
	client, err := s.Client()
	if err != nil {
		return err
	}
	result, err := client.Test(ctx)
	if err != nil {
		return err
	}
	if err := s.cfg.Update(func(c *config.Config) error {
		old := map[string]bool{}
		for _, g := range c.Feishu.AllowedGroups {
			old[g.ID] = g.Enabled
		}
		groups := make([]config.GroupEntry, 0, len(result.Groups))
		for _, g := range result.Groups {
			groups = append(groups, config.GroupEntry{ID: g.ChatID, Name: g.Name, Enabled: old[g.ChatID]})
		}
		c.Feishu.BotName = result.Bot.Name
		c.Feishu.BotOpenID = result.Bot.OpenID
		c.Feishu.AllowedGroups = groups
		return nil
	}); err != nil {
		return err
	}
	s.Restart()
	return nil
}

// SyncTeam 获取白名单群成员。未能证明人和 Bot 的对应关系时分别保留，不猜测配对。
func (s *Services) SyncTeam(ctx context.Context) error {
	client, err := s.Client()
	if err != nil {
		return err
	}
	snapshot := s.cfg.Snapshot()
	members := map[string]feishu.Member{}
	for _, g := range snapshot.Feishu.AllowedGroups {
		if !g.Enabled {
			continue
		}
		list, err := client.ListMembers(ctx, g.ID)
		if err != nil {
			return err
		}
		for _, m := range list {
			if m.ID != snapshot.Feishu.BotOpenID {
				members[m.ID] = m
			}
		}
	}
	return s.cfg.Update(func(c *config.Config) error {
		existing := map[string]bool{}
		for _, m := range c.Feishu.Colleagues {
			existing[m.UserOpenID] = true
			existing[m.BotOpenID] = true
		}
		for id, m := range members {
			if existing[id] {
				continue
			}
			entry := config.Colleague{ID: id, Name: m.Name}
			if m.Type == "user" {
				entry.UserOpenID = id
			} else if m.Type == "app" {
				entry.BotOpenID = id
				entry.BotName = m.Name
			} else {
				continue
			}
			c.Feishu.Colleagues = append(c.Feishu.Colleagues, entry)
		}
		return nil
	})
}

// Restart 停止上一个连接，再按当前运行模式决定是否建立新连接。
func (s *Services) Restart() {
	s.lifecycle.Lock()
	defer s.lifecycle.Unlock()
	s.stopLocked()
	c := s.cfg.Snapshot()
	if s.offline || s.ctx.Err() != nil || c.Mode != config.ModeFull || !c.Listening || c.Feishu.BotOpenID == "" || s.OnEvent == nil {
		return
	}
	client, err := s.Client()
	if err != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.ctx)
	s.cancel = cancel
	s.done = make(chan struct{})
	done := s.done
	go func() {
		defer close(done)
		defer s.setConnected(false)
		if err := client.ListenWithStatus(ctx, s.OnEvent, s.setConnected); err != nil && ctx.Err() == nil && s.OnConnectionLost != nil {
			s.OnConnectionLost()
		}
	}()
}

// Stop 停止长连接并等待 SDK 结束，避免同时建立两个连接。
func (s *Services) Stop() { s.lifecycle.Lock(); defer s.lifecycle.Unlock(); s.stopLocked() }

// stopLocked 在持有生命周期锁时等待旧连接退出。
func (s *Services) stopLocked() {
	if s.cancel != nil {
		s.cancel()
		<-s.done
		s.cancel = nil
		s.done = nil
	}
	s.setConnected(false)
}

// setConnected 只根据真实连接状态更新 SSE。
func (s *Services) setConnected(value bool) {
	s.mu.Lock()
	changed := s.health.FeishuConnected != value
	s.health.FeishuConnected = value
	s.mu.Unlock()
	if changed {
		s.events.Publish("status.changed")
	}
}
