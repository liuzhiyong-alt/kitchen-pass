// Package update 管理可信发布源的版本检查、校验下载与显式确认安装。
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

const (
	defaultFeed   = "https://github.com/liuzhiyong-alt/kitchen-pass/releases/latest/download/latest.json"
	checkInterval = 6 * time.Hour
)

// Config 描述用户本机配置的更新策略。AutoRestart 不绕过安装确认。
type Config struct {
	AutoCheck     bool   `json:"auto_check"`
	AutoDownload  bool   `json:"auto_download"`
	AutoRestart   bool   `json:"auto_restart"`
	MirrorPrefix  string `json:"mirror_prefix"`
	CustomFeedURL string `json:"custom_feed_url"`
}

// Options 描述当前构建、状态目录和状态变化通知。Executable 为空时使用当前程序路径。
type Options struct {
	Version    string
	DataDir    string
	Executable string
	Config     Config
	OnChange   func(Status)
}

// Asset 是发布包的 URL、精确字节数与 SHA-256。
type Asset struct {
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// Release 是来自可信源的发布清单。
type Release struct {
	Version string           `json:"version"`
	Notes   string           `json:"notes"`
	URL     string           `json:"url"`
	Assets  map[string]Asset `json:"assets"`
}

// Status 是供 HTTP/SSE 消费的更新状态快照。
type Status struct {
	CurrentVersion string    `json:"current_version"`
	State          string    `json:"status"`
	NewVersion     string    `json:"new_version"`
	Notes          string    `json:"notes"`
	URL            string    `json:"url"`
	Progress       int       `json:"progress"`
	Bytes          int64     `json:"bytes"`
	Total          int64     `json:"total"`
	CheckError     string    `json:"check_error,omitempty"`
	Error          string    `json:"error"`
	Dismissed      bool      `json:"dismissed"`
	DismissedUntil time.Time `json:"dismissed_until"`
	LastChecked    time.Time `json:"last_checked"`
}

// diskState 仅持久化必要的本机更新状态，暂存路径固定在 DataDir 内。
type diskState struct {
	Feed             string    `json:"feed"`
	Mirror           string    `json:"mirror"`
	Release          Release   `json:"release"`
	Ready            bool      `json:"ready"`
	LastChecked      time.Time `json:"last_checked"`
	DismissedVersion string    `json:"dismissed_version"`
	DismissedUntil   time.Time `json:"dismissed_until"`
}

// Manager 将长操作串行化，状态查询可与下载并行。
type Manager struct {
	op        sync.Mutex
	mu        sync.RWMutex
	options   Options
	state     Status
	disk      diskState
	source    *source
	assetName string
	transport transportFactory
}

// NewManager 初始化管理器；仅有效正式版本允许更新，源码构建不发网络请求。
func NewManager(opts Options) (*Manager, error) {
	if opts.DataDir == "" {
		return nil, errors.New("更新状态目录为空")
	}
	var err error
	if opts.Executable == "" {
		opts.Executable, err = os.Executable()
		if err != nil {
			return nil, err
		}
	}
	opts.Executable, err = filepath.Abs(opts.Executable)
	if err != nil {
		return nil, err
	}
	opts.DataDir, err = filepath.Abs(opts.DataDir)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(opts.DataDir, 0700); err != nil {
		return nil, err
	}
	src, err := newSource(opts.Config)
	if err != nil {
		return nil, err
	}
	m := &Manager{options: opts, source: src, assetName: platformAsset(runtime.GOOS, runtime.GOARCH), state: Status{CurrentVersion: opts.Version, State: "idle"}}
	if !validVersion(opts.Version) {
		m.state.State = "source"
		return m, nil
	}
	m.restore()
	return m, nil
}

// Status 获取状态快照，隐藏期限按当前时间实时计算。
func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.state
	s.Dismissed = s.NewVersion != "" && s.NewVersion == m.disk.DismissedVersion && time.Now().Before(m.disk.DismissedUntil)
	s.DismissedUntil = m.disk.DismissedUntil
	return s
}

// SetConfig 应用本地设置；发布源改变后丢弃此前暂存的版本与包。
func (m *Manager) SetConfig(cfg Config) error {
	src, err := newSource(cfg)
	if err != nil {
		return err
	}
	m.op.Lock()
	defer m.op.Unlock()
	changed := m.source.feed != src.feed || m.source.mirror != src.mirror
	m.options.Config = cfg
	m.source = src
	if changed && m.state.State != "source" {
		m.mu.Lock()
		m.disk = diskState{}
		m.state = Status{CurrentVersion: m.options.Version, State: "idle"}
		m.mu.Unlock()
		if err := m.persist(); err != nil {
			return m.fail(err)
		}
		_ = os.Remove(m.packagePath())
		m.notify()
	}
	return nil
}

// Run 在启动及每六小时按用户设置检查，直到应用取消上下文；不会安装。
func (m *Manager) Run(ctx context.Context) {
	tick := time.NewTicker(checkInterval)
	defer tick.Stop()
	for {
		m.op.Lock()
		auto := m.options.Config.AutoCheck
		m.op.Unlock()
		if auto {
			_ = m.Check(ctx)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// Check 手动检查版本，启用自动下载时继续下载。正式构建才执行。
func (m *Manager) Check(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.state.State == "source" {
		return nil
	}
	// 检查发布源不改变上一次安装结果，也不撤销已校验的待安装包。
	previous := m.Status()
	checkFailed := func(err error) error {
		m.change(func(s *Status) { *s = previous; s.CheckError = err.Error() })
		return err
	}
	m.change(func(s *Status) { s.State = "checking"; s.Error = ""; s.CheckError = "" })
	rel, err := m.source.check(ctx, m.transport)
	if err != nil {
		return checkFailed(err)
	}
	if !validVersion(rel.Version) {
		return checkFailed(errors.New("发布版本格式不合法"))
	}
	rel.Version = strings.TrimPrefix(rel.Version, "v")
	checked := time.Now()
	newer := newerVersion(rel.Version, m.options.Version)
	m.mu.Lock()
	m.disk.LastChecked = checked
	m.state.LastChecked = checked
	m.mu.Unlock()
	if !newer {
		m.mu.Lock()
		m.disk.Ready = false
		m.disk.Release = Release{}
		m.state = Status{CurrentVersion: m.options.Version, State: "latest", LastChecked: checked}
		m.mu.Unlock()
		_ = os.Remove(m.packagePath())
		if err = m.persist(); err != nil {
			return m.fail(err)
		}
		m.notify()
		return nil
	}
	asset, err := m.source.asset(rel, m.assetName)
	if err != nil {
		return checkFailed(err)
	}
	ready := m.disk.Ready && m.disk.Release.Version == rel.Version && m.disk.Release.Assets[m.assetName] == asset && verifyFile(m.packagePath(), asset) == nil
	m.mu.Lock()
	m.disk.Release = rel
	m.disk.Ready = ready
	m.state = Status{CurrentVersion: m.options.Version, NewVersion: rel.Version, Notes: rel.Notes, URL: rel.URL, Total: asset.Size, LastChecked: checked, State: "found"}
	if ready {
		m.state.State = "ready"
		m.state.Bytes = asset.Size
		m.state.Progress = 100
	}
	if !canInstall(m.options.Executable) {
		m.state.State = "available"
	}
	m.mu.Unlock()
	if err = m.persist(); err != nil {
		return m.fail(err)
	}
	m.notify()
	if m.options.Config.AutoDownload && m.state.State == "found" {
		return m.download(ctx)
	}
	return nil
}

// Download 下载当前发现的更新，校验后才进入 ready 状态。
func (m *Manager) Download(ctx context.Context) error {
	m.op.Lock()
	defer m.op.Unlock()
	return m.download(ctx)
}

// Dismiss 隐藏当前版本提醒 72 小时；更高版本不继承隐藏状态。
func (m *Manager) Dismiss() error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.state.NewVersion == "" {
		return errors.New("当前没有可隐藏的更新")
	}
	m.mu.Lock()
	m.disk.DismissedVersion = m.state.NewVersion
	m.disk.DismissedUntil = time.Now().Add(72 * time.Hour)
	m.mu.Unlock()
	if err := m.persist(); err != nil {
		return m.fail(err)
	}
	m.notify()
	return nil
}

// Apply 仅在用户明确确认后安装已校验更新。调用方先完成任务排空；restart 在替换后调用，
// 返回错误则回滚。nil 表示只安装，等待下次启动；调用方负责退出旧进程。
func (m *Manager) Apply(ctx context.Context, confirmed bool, restart func() error) error {
	if !confirmed {
		return errors.New("安装更新需要用户明确确认")
	}
	return m.ApplyApproved(ctx, m.Status(), restart)
}

// ApplyApproved 在同一操作锁内复核用户确认过的候选，防止同版本包在弹窗期间被刷新替换。
func (m *Manager) ApplyApproved(ctx context.Context, candidate Status, restart func() error) error {
	m.op.Lock()
	defer m.op.Unlock()
	if candidate.State != "ready" || candidate.NewVersion != m.state.NewVersion || !candidate.LastChecked.Equal(m.state.LastChecked) {
		return errors.New("待安装版本已变化，请重新确认")
	}
	if m.state.State != "ready" || !m.disk.Ready {
		return errors.New("没有已校验的更新包")
	}
	asset, err := m.source.asset(m.disk.Release, m.assetName)
	if err != nil {
		return m.fail(err)
	}
	m.change(func(s *Status) { s.State = "applying"; s.Error = "" })
	if err = install(ctx, m.options.Executable, m.packagePath(), asset, restart); err != nil {
		return m.fail(err)
	}
	m.mu.Lock()
	m.disk.Ready = false
	m.mu.Unlock()
	_ = os.Remove(m.packagePath())
	m.change(func(s *Status) { s.State = "installed" })
	return m.persist()
}

// CleanupOld 清理上一次成功更新遗留的旧 Windows 可执行文件；仅新进程启动时调用。
func (m *Manager) CleanupOld() error {
	m.op.Lock()
	defer m.op.Unlock()
	if m.state.State == "source" {
		return nil
	}
	return cleanupOld(m.options.Executable)
}

// change 更新快照，再在不持有状态锁时通知 UI。
func (m *Manager) change(fn func(*Status)) { m.mu.Lock(); fn(&m.state); m.mu.Unlock(); m.notify() }

// notify 通知回调；回调只应读取状态或推送事件，不应同步发起其他更新操作。
func (m *Manager) notify() {
	if m.options.OnChange != nil {
		m.options.OnChange(m.Status())
	}
}

// fail 记录错误并保持可重试的发布信息。
func (m *Manager) fail(err error) error {
	m.change(func(s *Status) { s.State = "error"; s.Error = err.Error() })
	return err
}

// packagePath 返回固定的暂存包文件名。
func (m *Manager) packagePath() string { return filepath.Join(m.options.DataDir, "update-package") }

// persist 原子写入状态文件，避免断电留下半份 JSON。
func (m *Manager) persist() error {
	m.mu.Lock()
	m.disk.Feed, m.disk.Mirror = m.source.feed, m.source.mirror
	data, err := json.Marshal(m.disk)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(m.options.DataDir, ".update-state-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(m.options.DataDir, "update-state.json"))
}

// restore 重新验证已暂存包，不信任状态文件中的 ready 标记。
func (m *Manager) restore() {
	f, err := os.Open(filepath.Join(m.options.DataDir, "update-state.json"))
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFeedSize+1))
	if err != nil || len(data) > maxFeedSize || json.Unmarshal(data, &m.disk) != nil || m.disk.Feed != m.source.feed || m.disk.Mirror != m.source.mirror {
		m.disk = diskState{}
		return
	}
	m.state.LastChecked = m.disk.LastChecked
	rel := m.disk.Release
	// 重启后以运行中的版本核实安装结果，兼容旧版留下的清单。
	if validVersion(rel.Version) && strings.TrimPrefix(rel.Version, "v") == strings.TrimPrefix(m.options.Version, "v") {
		m.state.State = "installed"
	}
	if !newerVersion(rel.Version, m.options.Version) {
		m.disk.Ready = false
		return
	}
	a, err := m.source.asset(rel, m.assetName)
	if err != nil {
		m.disk.Ready = false
		return
	}
	m.state.NewVersion = rel.Version
	m.state.Notes = rel.Notes
	m.state.URL = rel.URL
	m.state.Total = a.Size
	m.state.State = "found"
	if m.disk.Ready && verifyFile(m.packagePath(), a) == nil {
		m.state.State = "ready"
		m.state.Progress = 100
		m.state.Bytes = a.Size
	} else {
		m.disk.Ready = false
	}
	if !canInstall(m.options.Executable) {
		m.state.State = "available"
	}
}

// platformAsset 返回当前平台发布包的规范名称。
func platformAsset(goos, arch string) string {
	switch goos {
	case "darwin":
		return fmt.Sprintf("kitchen-pass-darwin-%s.zip", arch)
	case "windows":
		return fmt.Sprintf("kitchen-pass-windows-%s.exe", arch)
	}
	return ""
}
