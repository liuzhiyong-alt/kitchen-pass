package runner

import (
	"context"
	"testing"
)

// TestUploadImageOrigin 只允许当前 T3 同源接收图片和授权，拒绝跨源或用户信息。
func TestUploadImageOrigin(t *testing.T) {
	c := mcpClient{endpoint: "http://127.0.0.1:3773/mcp"}
	for _, target := range []string{"", "//example.invalid/file", "https://127.0.0.1:3773/file", "http://127.0.0.1:7777/file", "http://me@127.0.0.1:3773/file"} {
		if err := c.uploadImage(context.Background(), target, "image/png", nil); err == nil || err.Error() != "T3 上传地址无效" {
			t.Fatal(target, err)
		}
	}
}
