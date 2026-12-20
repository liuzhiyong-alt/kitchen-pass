// Package frontend 仅嵌入桌面运行所需的页面、脚本和样式，不对外提供测试及 Go 源码。
package frontend

import "embed"

// Assets 由本机 HTTP 服务挂载，浏览器与 Wails 使用相同的入口。
//
//go:embed index.html scripts/*.js styles/*.css
var Assets embed.FS
