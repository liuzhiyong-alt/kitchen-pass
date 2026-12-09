//go:build desktop_evidence && !headless && (windows || (darwin && cgo))

package desktop

import (
	"os"
	"strconv"
)

// evidenceOptions 仅在显式测试构建中启用本次离线 WebView2 的调试端口及独立数据目录。
func evidenceOptions() ([]string, string) {
	p := os.Getenv("KITCHEN_PASS_TEST_DEBUG_PORT")
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return nil, ""
	}
	return []string{"--remote-debugging-port=" + p, "--remote-debugging-address=127.0.0.1"}, os.Getenv("KITCHEN_PASS_TEST_WEBVIEW_DIR")
}
