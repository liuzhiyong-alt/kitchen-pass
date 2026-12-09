package config_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/config"
)

// TestPersistenceAndTeamExchange 验证配置、密钥分离及团队脱敏导入导出。
func TestPersistenceAndTeamExchange(t *testing.T) {
	dir := t.TempDir()
	m, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	c := m.Snapshot()
	if c.Version != 1 || c.Mode != "full" || !c.Listening || c.MCP.Bind != "127.0.0.1" || c.MCP.Port != 18900 || c.Guard.MaxBotTurns != 4 || c.Guard.TimeoutSeconds != 300 || !c.Update.AutoCheck || !c.Update.AutoDownload || c.Update.AutoRestart {
		t.Fatalf("defaults: %+v", c)
	}
	secret := config.Secrets{AppID: "cli_test", AppSecret: "secret-test-only", UserAccessToken: "user-test-only", RefreshToken: "refresh-test-only"}
	if err := m.SaveSecrets(secret); err != nil {
		t.Fatal(err)
	}
	if err := m.Update(func(c *config.Config) error {
		c.Mode = config.ModeMCPOnly
		c.Feishu.BotOpenID = "ou_self"
		c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "oc_team", Name: "开发", Enabled: true}}
		c.Feishu.Colleagues = []config.Colleague{{ID: "member", Name: "同事", Aliases: []string{"alias"}, BotOpenID: "ou_bot", UserOpenID: "ou_user", BotName: "同事-AI"}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []struct {
		name string
		mode os.FileMode
	}{{"config.json", 0644}, {"secrets.json", 0600}} {
		info, err := os.Stat(filepath.Join(dir, f.name))
		if err != nil {
			t.Fatal(err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != f.mode {
			t.Fatalf("%s mode: %v", f.name, info.Mode())
		}
	}
	shared, err := m.ExportTeam()
	if err != nil {
		t.Fatal(err)
	}
	disk, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, sensitive := range []string{secret.AppID, secret.AppSecret, secret.UserAccessToken, secret.RefreshToken} {
		if bytes.Contains(shared, []byte(sensitive)) || bytes.Contains(disk, []byte(sensitive)) {
			t.Fatal("secret leaked")
		}
	}
	if bytes.Contains(shared, []byte("ou_self")) {
		t.Fatal("local bot identity leaked")
	}
	var team map[string]json.RawMessage
	if err := json.Unmarshal(shared, &team); err != nil || len(team) != 2 || team["allowed_groups"] == nil || team["colleagues"] == nil {
		t.Fatalf("team export: %s %v", shared, err)
	}
	reopened, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Secrets() != secret || reopened.Snapshot().Mode != config.ModeMCPOnly || reopened.Snapshot().Feishu.Colleagues[0].Aliases[0] != "alias" {
		t.Fatal("数据未重开持久化")
	}
	other, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Update(func(c *config.Config) error { c.Feishu.BotOpenID = "other"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := other.ImportTeam(shared); err != nil {
		t.Fatal(err)
	}
	got := other.Snapshot()
	if got.Feishu.BotOpenID != "other" || got.Mode != config.ModeFull || got.Feishu.AllowedGroups[0].ID != "oc_team" || got.Feishu.Colleagues[0].BotName != "同事-AI" || other.Secrets() != (config.Secrets{}) {
		t.Fatalf("import: %+v", got)
	}
}

// TestInvalidUpdateIsNotPublished 确认验证、回调失败或写入失败不会发布部分配置。
func TestInvalidUpdateIsNotPublished(t *testing.T) {
	dir := t.TempDir()
	m, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*config.Config) error{
		func(c *config.Config) error { c.MCP.Port = 70000; return nil },
		func(c *config.Config) error { c.Mode = "bogus"; return nil },
		func(c *config.Config) error { c.Guard.MaxBotTurns = 0; return nil },
		func(c *config.Config) error {
			c.Feishu.AllowedGroups = []config.GroupEntry{{ID: "g"}, {ID: "g"}}
			return nil
		},
		func(c *config.Config) error { c.Listening = false; return errors.New("abort") },
	} {
		if err := m.Update(change); err == nil {
			t.Fatal("invalid update accepted")
		}
	}
	if err := m.ImportTeam([]byte(`{"allowed_groups":[],"colleagues":[{"id":""}]}`)); err == nil {
		t.Fatal("invalid import accepted")
	}
	if err := m.ImportTeam([]byte(`{}`)); err == nil {
		t.Fatal("missing arrays accepted")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("invalid update changed disk")
	}
	if err := os.Rename(path, path+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := m.Update(func(c *config.Config) error { c.Listening = false; return nil }); err == nil {
		t.Fatal("write failure not returned")
	}
	if !m.Snapshot().Listening || m.Snapshot().MCP.Port != 18900 {
		t.Fatal("failed update changed memory")
	}
}

// TestConcurrentSnapshots 验证并发更新不会丢失，且读者无法修改共享切片。
func TestConcurrentSnapshots(t *testing.T) {
	dir := t.TempDir()
	m, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	aliases := []string{"original"}
	if err := m.Update(func(c *config.Config) error {
		c.Feishu.Colleagues = []config.Colleague{{ID: "c", Aliases: aliases}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	aliases[0] = "changed"
	snap := m.Snapshot()
	snap.Feishu.Colleagues[0].Aliases[0] = "changed again"
	if m.Snapshot().Feishu.Colleagues[0].Aliases[0] != "original" {
		t.Fatal("snapshot aliases shared")
	}
	const count = 20
	var wg sync.WaitGroup
	for i := 0; i < count; i++ {
		wg.Go(func() {
			if err := m.Update(func(c *config.Config) error { c.Guard.MaxBotTurns++; return nil }); err != nil {
				t.Error(err)
			}
			if m.Snapshot().Guard.MaxBotTurns < 4 {
				t.Error("invalid snapshot")
			}
		})
	}
	wg.Wait()
	reopened, err := config.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reopened.Snapshot().Guard.MaxBotTurns; got != 4+count {
		t.Fatalf("lost update: %d", got)
	}
}

// TestEmptyTeamRoundTrip 确认删除所有成员后仍然能够导出并导入空团队。
func TestEmptyTeamRoundTrip(t *testing.T) {
	m, err := config.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Update(func(c *config.Config) error { c.Feishu.AllowedGroups = nil; c.Feishu.Colleagues = nil; return nil }); err != nil {
		t.Fatal(err)
	}
	data, err := m.ExportTeam()
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ImportTeam(data); err != nil {
		t.Fatal(err)
	}
	if c := m.Snapshot(); len(c.Feishu.AllowedGroups) != 0 || len(c.Feishu.Colleagues) != 0 {
		t.Fatal("team not empty")
	}
}

// TestMalformedConfigNotOverwritten 确认损坏文件不会被静默重置。
func TestMalformedConfigNotOverwritten(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	bad := []byte("{broken")
	if err := os.WriteFile(path, bad, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Open(dir); err == nil {
		t.Fatal("malformed config accepted")
	}
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, bad) {
		t.Fatal("malformed file overwritten")
	}
}
