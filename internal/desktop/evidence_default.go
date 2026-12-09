//go:build !desktop_evidence && !headless && (windows || (darwin && cgo))

package desktop

// evidenceOptions 在普通构建中不启用任何额外浏览器调试能力。
func evidenceOptions() ([]string, string) { return nil, "" }
