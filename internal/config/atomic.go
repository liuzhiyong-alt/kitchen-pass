package config

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/liuzhiyong-alt/kitchen-pass/internal/appdir"
)

// writeJSON 同目录写临时文件并同步，再原子替换目标，避免写入中断破坏原配置。
func writeJSON(path string, value any, mode os.FileMode) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if mode == 0600 {
		if err := appdir.PrivateFile(file.Name()); err != nil {
			return err
		}
	}
	if _, err := file.Write(append(data, '\n')); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return replaceFile(file.Name(), path)
}
