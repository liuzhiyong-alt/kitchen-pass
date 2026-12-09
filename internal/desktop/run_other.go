//go:build headless || (!windows && (!darwin || !cgo))

package desktop

// Run 明确返回不支持错误，由主进程决定是否运行 headless HTTP 服务。
func Run(string, Hooks) error { return ErrUnsupported }
