//go:build !windows && !darwin

package autostart

// systemBackend 明确告知调用方当前平台没有原生自启实现。
func systemBackend() (startupBackend, error) { return nil, ErrUnsupported }
