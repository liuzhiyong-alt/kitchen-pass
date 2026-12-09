package autostart

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const agentLabel = "com.kitchenpass.app"

// launchAgent 管理一个用户级 plist；不调用 launchctl，避免启用即启动第二个进程。
type launchAgent struct{ path string }

// enabled 返回 LaunchAgent 文件是否存在。
func (a launchAgent) enabled() (bool, error) {
	_, err := os.Stat(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// launchAgentPlist 转义可执行文件路径并生成登录时运行一次的 plist。
func launchAgentPlist(exe string) []byte {
	var escaped bytes.Buffer
	_ = xml.EscapeText(&escaped, []byte(exe))
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>%s</string>
<key>ProgramArguments</key><array><string>%s</string></array>
<key>RunAtLoad</key><true/>
</dict></plist>
`, agentLabel, escaped.String()))
}

// install 先写同目录临时文件，再原子替换启动项，避免半写的 plist。
func (a launchAgent) install(exe string) error {
	dir := filepath.Dir(a.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".kitchen-pass-*.plist")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(launchAgentPlist(exe))
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), a.path)
}

// remove 幂等删除当前应用的 LaunchAgent 文件。
func (a launchAgent) remove() error {
	err := os.Remove(a.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
