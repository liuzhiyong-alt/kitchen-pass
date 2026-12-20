# 构建产物只写入 dist；发布由 GitHub Actions 的 tag 工作流完成。
# 所有命令通过 mise exec 使用 mise.toml 固定的 Go 和 Node.js 版本。
# ?= 表示默认值，可以在执行 make 时通过 变量名=值 覆盖。

# 正式构建版本号，例如 VERSION=0.2.0；构建和生成更新文件时必须指定。
VERSION ?=
# GitHub 仓库地址中的 用户名/仓库名，用于生成自动更新下载链接。
REPO ?= liuzhiyong-alt/kitchen-pass
# macOS 构建架构：arm64 为 Apple Silicon，amd64 为 Intel Mac。
DARWIN_ARCH ?= arm64
# Windows 构建架构：amd64 为常见的 Intel/AMD 64 位电脑，arm64 为 ARM 电脑。
WINDOWS_ARCH ?= amd64

# 声明这些名称是执行命令而不是文件，避免存在同名文件时 make 跳过执行。
.PHONY: run build-darwin build-windows release-feed test-update

# 本地启动桌面应用（开发模式，不生成正式发布包）。
# 用法：make run
# 离线测试：make run ARGS="-offline"
# ARGS 用于传递应用启动参数，例如 -data-dir、-port、-headless。
run:
	mise exec -- go run . $(ARGS)

# 构建 macOS 正式应用，仅能在 macOS 上执行，生成签名后的 .app 、首装 .dmg 和更新 .zip。
# 用法：make build-darwin VERSION=0.2.0
# 输出：dist/Kitchen Pass.app、dist/kitchen-pass-darwin-arm64.{dmg,zip}（默认架构）。
build-darwin:
	mise exec -- node build/release.mjs build darwin $(DARWIN_ARCH) $(VERSION)

# 构建 Windows 正式应用，可在 macOS 上交叉编译，也可在 Windows 上编译。
# 用法：make build-windows VERSION=0.2.0
# 输出：dist/kitchen-pass-windows-amd64.exe（默认架构）。
build-windows:
	mise exec -- node build/release.mjs build windows $(WINDOWS_ARCH) $(VERSION)

# 根据 dist 下已构建的两个默认架构安装包生成自动更新所需的文件。
# 用法：make release-feed VERSION=0.2.0
# 输出：latest.json（版本、下载链接、文件大小、SHA-256）和 checksums.txt（文件校验值）。
# 此命令仅生成本地文件，不上传 GitHub，也不会发布新版本。
release-feed:
	mise exec -- node build/release.mjs feed dist $(VERSION) $(REPO)

# 运行自动更新模块和发布构建脚本的单元测试，不启动桌面应用。
# 用法：make test-update
# 第一行测试 Go 更新模块，第二行测试 Node.js 发布脚本。
test-update:
	mise exec -- go test ./internal/update/...
	mise exec -- node --test build/release.test.mjs
