# 构建产物只写入 dist；发布由 GitHub Actions 的 tag 工作流完成。
VERSION ?=
REPO ?= liuzhiyong-alt/kitchen-pass
DARWIN_ARCH ?= arm64
WINDOWS_ARCH ?= amd64

.PHONY: run build-darwin build-windows release-feed test-update

# 本地启动桌面应用，可通过 ARGS 传递启动参数。
run:
	mise exec -- go run . $(ARGS)

build-darwin:
	mise exec -- node build/release.mjs build darwin $(DARWIN_ARCH) $(VERSION)

build-windows:
	mise exec -- node build/release.mjs build windows $(WINDOWS_ARCH) $(VERSION)

release-feed:
	mise exec -- node build/release.mjs feed dist $(VERSION) $(REPO)

test-update:
	mise exec -- go test ./internal/update/...
	mise exec -- node --test build/release.test.mjs
