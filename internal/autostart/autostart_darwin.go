package autostart

import (
	"os"
	"path/filepath"
)

// systemBackend 指向当前用户的 Kitchen Pass LaunchAgent。
func systemBackend() (startupBackend, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	return launchAgent{path: filepath.Join(home, "Library", "LaunchAgents", agentLabel+".plist")}, nil
}
