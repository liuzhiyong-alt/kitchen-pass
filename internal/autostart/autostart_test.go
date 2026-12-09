package autostart

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeValues 用内存模拟注册表值，测试不会触碰当前用户真实注册表。
type fakeValues map[string]string

func (f fakeValues) read(name string) (string, error) { return f[name], nil }
func (f fakeValues) write(name, value string) error   { f[name] = value; return nil }
func (f fakeValues) remove(name string) error         { delete(f, name); return nil }

// TestRunEntry 验证带空格路径、幂等切换及不影响其他启动项。
func TestRunEntry(t *testing.T) {
	values := fakeValues{"Other app": "other.exe"}
	entry := runEntry{values}
	assertEnabled(t, entry, false)
	exe := `C:\Program Files\Kitchen Pass\kitchen-pass.exe`
	for range 2 {
		if err := entry.install(exe); err != nil {
			t.Fatal(err)
		}
	}
	assertEnabled(t, entry, true)
	if values[entryName] != `"`+exe+`"` {
		t.Fatalf("启动命令: %q", values[entryName])
	}
	for range 2 {
		if err := entry.remove(); err != nil {
			t.Fatal(err)
		}
	}
	assertEnabled(t, entry, false)
	if values["Other app"] != "other.exe" {
		t.Fatal("修改了其他应用启动项")
	}
}

// TestLaunchAgent 在临时目录验证真实 plist 文件生成、XML 转义、覆盖和删除。
func TestLaunchAgent(t *testing.T) {
	agent := launchAgent{filepath.Join(t.TempDir(), "LaunchAgents", agentLabel+".plist")}
	assertEnabled(t, agent, false)
	exe := "/Applications/Kitchen & Pass.app/Contents/MacOS/kitchen-pass"
	for range 2 {
		if err := agent.install(exe); err != nil {
			t.Fatal(err)
		}
	}
	assertEnabled(t, agent, true)
	data, err := os.ReadFile(agent.path)
	if err != nil {
		t.Fatal(err)
	}
	decoder := xml.NewDecoder(strings.NewReader(string(data)))
	found := false
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if c, ok := token.(xml.CharData); ok && string(c) == exe {
			found = true
		}
	}
	if !found || !strings.Contains(string(data), "<key>RunAtLoad</key><true/>") {
		t.Fatalf("错误 plist: %s", data)
	}
	for range 2 {
		if err = agent.remove(); err != nil {
			t.Fatal(err)
		}
	}
	assertEnabled(t, agent, false)
}

// assertEnabled 检查后端开关状态。
func assertEnabled(t *testing.T, backend startupBackend, want bool) {
	t.Helper()
	got, err := backend.enabled()
	if err != nil || got != want {
		t.Fatalf("自启状态 = %v, %v, 预期 %v", got, err, want)
	}
}
