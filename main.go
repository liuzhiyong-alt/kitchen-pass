package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/app"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/autostart"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/bridge"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/desktop"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/feishu"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/gui"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/mcpserver"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/singleinstance"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/store"
	"github.com/liuzhiyong-alt/kitchen-pass/internal/update"
)

// version 由发布构建注入，开发构建不自动更新。
var version = "dev"

// startOptions 定义独立数据目录、开发验收与升级交接参数。
type startOptions struct {
	dir                             string
	port                            int
	headless, offline, waitInstance bool
}

// main 解析启动参数并建立本地应用运行环境。
func main() {
	var opts startOptions
	flag.StringVar(&opts.dir, "data-dir", "", "覆盖本地数据目录")
	flag.IntVar(&opts.port, "port", 0, "覆盖本机 HTTP 端口")
	flag.BoolVar(&opts.headless, "headless", false, "不启动桌面窗口")
	flag.BoolVar(&opts.offline, "offline", false, "不连接飞书、T3 或更新源")
	flag.BoolVar(&opts.waitInstance, "wait-instance", false, "安装升级后等待旧实例退出")
	showVersion := flag.Bool("version", false, "打印版本")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if opts.dir == "" {
		var err error
		opts.dir, err = appdir.Resolve()
		if err != nil {
			log.Fatal(err)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, opts); err != nil {
		log.Fatal(err)
	}
}

// acquireInstance 在读取可写配置与数据库前取得锁；升级重启等待旧进程释放锁。
func acquireInstance(ctx context.Context, opts startOptions) (*singleinstance.Lock, error) {
	lock, err := singleinstance.Acquire(opts.dir)
	if !errors.Is(err, singleinstance.ErrAlreadyRunning) {
		return lock, err
	}
	if !opts.waitInstance {
		c := config.Default()
		if b, e := os.ReadFile(filepath.Join(opts.dir, "config.json")); e == nil {
			_ = json.Unmarshal(b, &c)
		}
		wakeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		return nil, singleinstance.Wake(wakeCtx, fmt.Sprintf("http://127.0.0.1:%d", c.MCP.Port))
	}
	waitCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			return nil, waitCtx.Err()
		case <-ticker.C:
			lock, err = singleinstance.Acquire(opts.dir)
			if !errors.Is(err, singleinstance.ErrAlreadyRunning) {
				return lock, err
			}
		}
	}
}

// run 初始化本地状态、建立服务连接，再在主线程运行桌面壳。
func run(ctx context.Context, opts startOptions) error {
	lock, err := acquireInstance(ctx, opts)
	if err != nil || lock == nil {
		return err
	}
	defer lock.Close()
	cfg, err := config.Open(opts.dir)
	if err != nil {
		return err
	}
	if err := cfg.Update(func(c *config.Config) error {
		if opts.port != 0 {
			c.MCP.Port = opts.port
		}
		c.MCP.Bind = "127.0.0.1"
		c.Update.AutoRestart = false
		if !opts.offline && !opts.headless {
			if enabled, e := autostart.Enabled(); e == nil {
				c.UI.AutoStart = enabled
			}
		}
		return nil
	}); err != nil {
		return err
	}
	db, err := store.Open(opts.dir)
	if err != nil {
		return err
	}
	defer db.Close()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := gui.NewEvents()
	services := app.NewServices(ctx, cfg, events, opts.offline)
	updates, err := update.NewManager(update.Options{Version: version, DataDir: opts.dir, Config: updateConfig(cfg.Snapshot().Update), OnChange: func(update.Status) { events.Publish("update.changed") }})
	if err != nil {
		return err
	}
	notifier := &notices{cfg: cfg, db: db, enabled: !opts.offline && !opts.headless, topicStates: map[string]string{}}
	var approvals *app.Approvals
	approvals = app.NewApprovals(func() {
		events.Publish("approval.changed")
		if notifier.enabled && notifier.newApprovals(approvals) {
			notifier.send("Kitchen Pass · 待发送确认", "请在总览核对收件人和内容，再决定是否发送。")
		}
	})
	collaboration := &app.Collaboration{Config: cfg, Store: db, Services: services, Approvals: approvals, Notify: func() { events.Publish("topic.updated") }}
	messenger := app.BridgeMessenger{Collaboration: collaboration}
	services.OnConnectionLost = func() {
		notifier.send("Kitchen Pass · 飞书连接异常", "飞书长连接停止，请打开控制台检查。")
	}
	engine := bridge.New(cfg, db, bridge.Options{Runner: services, HistoryReader: collaboration, OnTerminal: approvals.StopPeer, Messenger: messenger, ApproveReply: messenger.Approve, OnUpdate: func(u bridge.Update) { events.Publish("topic.updated"); notifier.topic(u) }})
	defer func() {
		cancel()
		services.Stop()
		stopCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = engine.Close(stopCtx)
	}()
	services.OnEvent = func(ctx context.Context, event feishu.Event) error {
		mentions := make([]string, 0, len(event.Mentions))
		for _, m := range event.Mentions {
			mentions = append(mentions, m.ID)
		}
		content, terminal := incomingText(event, cfg.Snapshot().Feishu.BotOpenID)
		disposition, err := engine.Handle(ctx, bridge.Event{Terminal: terminal, MessageID: event.MessageID, ThreadID: event.ThreadID, RootMessageID: event.RootMessageID, ChatID: event.ChatID, SenderID: event.SenderID, SenderType: event.SenderType, Content: content, Mentions: mentions, Timestamp: event.Timestamp})
		if err == nil && disposition == bridge.Accepted && slices.Contains(mentions, cfg.Snapshot().Feishu.BotOpenID) {
			notifier.sendTopic("Kitchen Pass · 新协作消息", "收到已授权团队话题的提及，请查看话题记录。", cmp.Or(event.ThreadID, event.RootMessageID, event.MessageID))
		}
		return err
	}
	mcp := mcpserver.New(collaboration, db, func() { events.Publish("mcp.called") })
	calls := &mcpRequests{next: mcp}
	api := &gui.API{Config: cfg, Store: db, Events: events, MCP: calls}
	mcp.Agent = gui.Agent{API: api, ClientForApp: services.ClientForApp, Confirm: func(ctx context.Context, notice string) bool {
		return !opts.headless && !opts.offline && desktop.ConfirmAction(ctx, "确认 Agent 操作", notice, "确认应用")
	}}
	host := app.NewHTTPHost(api.Handler())
	defer host.Close()
	api.Ops = makeOperations(ctx, cancel, opts, services, updates, host, engine, approvals, calls)
	if !opts.headless {
		api.Ops.OpenBrowser = desktop.OpenBrowser
	}
	api.Ops.MCPStatus = mcp.Status
	api.Ops.PendingApprovals = func() any { return approvals.List() }
	api.Ops.ApprovalResults = func() any { return approvals.Results() }
	api.Ops.RetryApproval = func(id string) error { return messenger.Retry(ctx, id) }
	api.Ops.ConfirmTrust = func(ctx context.Context, notice string) bool {
		return !opts.offline && !opts.headless && desktop.ConfirmAction(ctx, "允许与指定机器人自动讨论", notice, "允许自动讨论")
	}
	api.Ops.DecideApproval = approvals.Decide
	api.Ops.Discussions = func() any { return approvals.Discussions() }
	api.Ops.StopDiscussion = approvals.StopDiscussion
	api.Ops.StopTrusted = approvals.StopTrusted
	api.Ops.ApproveDiscussion = func(ctx context.Context, id string) error {
		p, ok := approvals.Get(id)
		if opts.headless || opts.offline || !ok || p.DiscussionPeer == "" || !desktop.ConfirmAction(ctx, "连续讨论", p.DiscussionNotice()+"\n\n"+p.Content, "同意并发送") {
			return fmt.Errorf("未确认连续讨论")
		}
		return approvals.DecideDiscussion(id)
	}
	api.Ops.ConfirmApproval = func(ctx context.Context, id string) bool {
		if opts.headless || opts.offline {
			return false
		}
		p, ok := approvals.Get(id)
		return ok && desktop.ConfirmSend(ctx, p.Target, p.Content)
	}
	url, err := host.Listen(cfg.Snapshot().MCP.Port)
	if err != nil {
		return err
	}
	fmt.Println("Kitchen Pass", version, url)
	if !opts.offline {
		if err := engine.RestorePending(ctx); err != nil {
			return err
		}
		go services.Recheck(ctx)
		services.Restart()
		go updates.Run(ctx)
		if version != "dev" {
			_ = updates.CleanupOld()
		}
	}
	if opts.headless {
		<-ctx.Done()
		return nil
	}
	go func() { <-ctx.Done(); desktop.Stop() }()
	hooks := desktopHooks(ctx, cancel, cfg, api, host)
	hooks.WindowFile = filepath.Join(opts.dir, "window.json")
	return desktop.Run(url, hooks)
}

// displayMessage 只替换飞书结构化提及中的占位符，身份校验仍使用原始 OpenID。
func displayMessage(event feishu.Event) string {
	mentions := slices.Clone(event.Mentions)
	// 长键优先，避免把 @_user_10 的开头误替换成第一个人。
	slices.SortFunc(mentions, func(a, b feishu.Mention) int { return len(b.Key) - len(a.Key) })
	var pairs []string
	for _, m := range mentions {
		if m.Key != "" && m.Name != "" {
			pairs = append(pairs, m.Key, "@"+m.Name)
		}
	}
	if len(pairs) == 0 {
		return event.Content
	}
	return strings.NewReplacer(pairs...).Replace(event.Content)
}

// incomingText 只识别来自机器人的结构化提及。反馈只记录，避免总结再次唤醒模型。
func incomingText(e feishu.Event, self string) (string, bool) {
	if e.SenderType == "app" && len(e.Mentions) == 1 && e.Mentions[0].ID == self && e.Mentions[0].Key != "" {
		key := e.Mentions[0].Key
		raw := strings.TrimSpace(e.Content)
		text := strings.TrimSpace(strings.TrimPrefix(raw, key))
		if strings.HasPrefix(raw, key) && (strings.HasPrefix(text, "【反馈】") || strings.HasPrefix(text, "【结论】")) {
			return text, true
		}
	}
	return displayMessage(e), false
}
