# 开发与发布验收

## 本地回归

在仓库根目录运行。工具版本见 [mise.toml](../mise.toml)。下面以 Mac 为例，测试程序使用独立临时目录，无需连接真实飞书或 T3。

```sh
mise install
mise exec -- go test -race ./...
mise exec -- go vet ./...
mkdir -p dist
mise exec -- go build -o dist/kitchen-pass-dev .
CHROMIUM_PATH="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" \
KITCHEN_PASS_OFFLINE_BINARY="$PWD/dist/kitchen-pass-dev" \
mise exec -- node --test --test-concurrency=1 frontend/tests/*.test.mjs build/release.test.mjs
mise exec -- node scripts/smoke.mjs dist/kitchen-pass-dev
```

浏览器契约测试使用本地测试服务。设置 `KITCHEN_PASS_OFFLINE_BINARY` 才会额外启动真实 Go 程序，验证配置持久化、导入取消和端口校验。浏览器测试不能代替原生窗口验收。

## Windows 原生窗口

```powershell
mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke
mise exec -- go build -tags desktop_evidence -o dist/kitchen-pass-native-smoke.exe .
mise exec -- node scripts/native-smoke.mjs dist/kitchen-pass-native-smoke.exe dist/native-smoke
```

`desktop_evidence` 仅供离线测试。它为测试 WebView2 开启本机调试端口，正式构建不使用此标签。

## 发布检查

- **消息处理**　用专用测试会话勾选自动处理。取消确认后保留草稿，确认后编辑器关闭。重新打开和重启后都要核对保存结果。测试清除凭证时使用独立数据目录。
- **安装与升级**　核对发布页与校验清单。Mac 验证 DMG 拖拽安装和 ZIP 升级，Windows 验证 EXE 启动。用旧版副本测试更新，避免覆盖日常使用的应用。
- **真实协作**　在获得授权的测试群中，由两端各自使用独立机器人。核对原话题中的真人补充、资料权限、追问和终止反馈。以平台实际回执判断送达，不能靠待审批数推断。

## 可追溯记录

- [v0.1.3 发布流水线](https://github.com/liuzhiyong-alt/kitchen-pass/actions/runs/50629067078) 验证了双端构建、成品无界面启动、Mac 镜像复制和 Windows 浏览器交互。
- [双机资料协作](https://github.com/liuzhiyong-alt/kitchen-pass/blob/v0.1.3/docs/ACCEPTANCE.md#materials) 和[连续讨论](https://github.com/liuzhiyong-alt/kitchen-pass/blob/v0.1.3/docs/ACCEPTANCE.md#discussion) 记录了真实飞书话题的收发过程和测试边界。
- 旧原型、截图、决策日志和分阶段验证材料保存在 [v0.1.3 文档快照](https://github.com/liuzhiyong-alt/kitchen-pass/tree/v0.1.3/docs)。
