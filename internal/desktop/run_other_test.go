//go:build headless || (!windows && (!darwin || !cgo))

package desktop

import (
	"errors"
	"testing"
)

// TestHeadlessFallback 验证不支持的桌面构建可以由主进程明确识别。
func TestHeadlessFallback(t *testing.T) {
	if err := Run("http://127.0.0.1:18900", Hooks{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("错误回退行为: %v", err)
	}
}
