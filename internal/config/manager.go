package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
)

// Manager 串行化写入，只有磁盘保存成功后才发布新的内存配置。
type Manager struct {
	mu      sync.RWMutex
	dir     string
	config  Config
	secrets Secrets
}

// Open 加载已有配置，缺失文件则使用默认值并创建；不覆盖损坏文件。
func Open(dir string) (*Manager, error) {
	if err := appdir.Ensure(dir); err != nil {
		return nil, err
	}
	m := &Manager{dir: dir, config: Default()}
	if err := loadJSON(filepath.Join(dir, "config.json"), &m.config, 0644); err != nil {
		return nil, err
	}
	if m.config.Guard.SystemPrompt == legacySystemPrompt {
		m.config.Guard.SystemPrompt = DefaultSystemPrompt
	}
	if err := m.config.validate(); err != nil {
		return nil, err
	}
	if err := loadJSON(filepath.Join(dir, "secrets.json"), &m.secrets, 0600); err != nil {
		return nil, err
	}
	return m, nil
}

// Snapshot 返回调用方独立持有的配置副本。
func (m *Manager) Snapshot() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return cloneConfig(m.config)
}

// Secrets 返回当前密钥副本。
func (m *Manager) Secrets() Secrets {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.secrets
}

// Update 在独立副本上修改配置，校验并原子写入后生效；回调内不可再次调用 Manager。
func (m *Manager) Update(change func(*Config) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := cloneConfig(m.config)
	if err := change(&next); err != nil {
		return err
	}
	// 改绑、停用、修改提示词或团队身份后，历史授权不得复活。
	if !next.Processing.Enabled {
		next.Processing.AutoReplyConfirmed = false
	}
	if m.config.Processing != next.Processing || m.config.Runner != next.Runner || m.config.Guard != next.Guard || m.config.Listening != next.Listening || m.config.Mode != next.Mode || !reflect.DeepEqual(m.config.Feishu, next.Feishu) {
		next.Trusted = nil
	}
	// 已保存的旧值允许原样读取，新的轮次设置必须满足护栏上限。
	if next.Guard.MaxBotTurns != m.config.Guard.MaxBotTurns && next.Guard.MaxBotTurns > 100 {
		return fmt.Errorf("自动回复轮次应为 1 至 100 的整数")
	}
	if err := next.validate(); err != nil {
		return err
	}
	// 回调可能保留传入切片，不能直接共享给 Manager；空列表统一为数组。
	next = cloneConfig(next)
	if err := writeJSON(filepath.Join(m.dir, "config.json"), next, 0644); err != nil {
		return err
	}
	m.config = next
	return nil
}

// SaveSecrets 原子写入独立密钥文件，失败不修改当前状态。
func (m *Manager) SaveSecrets(secrets Secrets) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeJSON(filepath.Join(m.dir, "secrets.json"), secrets, 0600); err != nil {
		return err
	}
	m.secrets = secrets
	return nil
}

// ExportTeam 导出团队共享白名单及通讯录，不包含本机机器人配置或密钥。
func (m *Manager) ExportTeam() ([]byte, error) {
	cfg := m.Snapshot()
	return json.MarshalIndent(TeamConfig{cfg.Feishu.AllowedGroups, cfg.Feishu.Colleagues}, "", "  ")
}

// ImportTeam 替换团队共享配置，保留本机身份、运行设置与密钥。
func (m *Manager) ImportTeam(data []byte) error {
	var team *TeamConfig
	if err := json.Unmarshal(data, &team); err != nil {
		return err
	}
	if team == nil || team.AllowedGroups == nil || team.Colleagues == nil {
		return errors.New("团队配置必须包含 allowed_groups 和 colleagues 数组")
	}
	return m.Update(func(c *Config) error {
		c.Feishu.AllowedGroups = team.AllowedGroups
		c.Feishu.Colleagues = team.Colleagues
		return nil
	})
}

// cloneConfig 复制所有可变切片，隔离配置的不同读写者。
func cloneConfig(c Config) Config {
	c.Trusted = slices.Clone(c.Trusted)
	c.Feishu.AllowedGroups = slices.Clone(c.Feishu.AllowedGroups)
	c.Feishu.Colleagues = slices.Clone(c.Feishu.Colleagues)
	// 保证空通讯录也能按数组导出、重新导入。
	if c.Feishu.AllowedGroups == nil {
		c.Feishu.AllowedGroups = []GroupEntry{}
	}
	if c.Feishu.Colleagues == nil {
		c.Feishu.Colleagues = []Colleague{}
	}
	for i := range c.Feishu.Colleagues {
		c.Feishu.Colleagues[i].Aliases = slices.Clone(c.Feishu.Colleagues[i].Aliases)
	}
	return c
}

// loadJSON 仅在文件不存在时创建默认内容；限制密钥文件的权限。
func loadJSON(path string, value any, mode os.FileMode) error {
	// 读取密钥前收紧既有文件权限。
	if mode == 0600 {
		if err := appdir.PrivateFile(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return writeJSON(path, value, mode)
	}
	if err != nil {
		return err
	}
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) {
		return fmt.Errorf("读取 %s: 需要 JSON 对象", filepath.Base(path))
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("读取 %s: %w", filepath.Base(path), err)
	}
	return os.Chmod(path, mode)
}

// DataDir 返回当前实例实际使用的目录，供卸载前备份与清理指引使用。
func (m *Manager) DataDir() string { return m.dir }
