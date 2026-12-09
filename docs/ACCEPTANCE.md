# 开发验收记录

## 当前实现

基准：`e77bea1`（确认版设计与静态原型）。正式界面使用原型的视觉语言和五页结构，`prototype/index.html` 原文件保留。所有数据来自运行中的 Go 后端，初始状态不填充展示用假数据。

| 模块 | 实现及验收范围 |
|---|---|
| 本地存储 | `internal/config`、`internal/store`：配置与密钥分离、权限、脱敏导入导出、SQLite WAL、四表及去重 |
| 五页控制台 | `internal/gui`：总览、话题、飞书与团队、MCP、设置；REST、SSE；真实 Windows WebView2 验收 |
| 飞书 | `internal/feishu`：官方 SDK WebSocket、OpenAPI Bot/群/成员/消息、授权文档读取；本地 TLS 测试服务验证，不连接真实团队 |
| 本地 MCP | `internal/mcpserver`：初始化、会话、四工具、取消、脱敏审计；真实离线程序验证 |
| 协作状态机 | `internal/bridge`：身份与群白名单、过滤、去重、同话题串行、轮次、暂停、取消、人工插话；测试使用本地受控 Runner |
| T3 | `internal/runner`：发现 runtime 文件、loopback MCP 连通性、JSON/SSE 与会话；明确区分连接成功和可强制只读执行 |
| 原生桌面 | `internal/desktop`、`internal/singleinstance`、`internal/autostart`：Wails、托盘、隐藏/呼出、单实例、自启适配器 |
| 更新与构建 | `internal/update`、`build`、`.github/workflows/release.yml`：版本 Feed、下载校验、安全解包、原地替换、回滚、发布构建 |

## 可重复验收

在仓库根目录，通过 mise 执行。Go 与 Node 的版本分别固定在 `mise.toml` 中。

```bash
mise install
mise exec -- go test ./... -count=1 -timeout=60s
mise exec -- go vet ./...
mise exec -- node --test internal/gui/uitest/ui.test.mjs build/release.test.mjs
```

Windows 实际应用验收（使用临时离线数据目录，不读写真实协作配置）：

```bash
mise exec -- go build -o dist/kitchen-pass-dev.exe .
mise exec -- node scripts/smoke.mjs dist/kitchen-pass-dev.exe
mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke
mise exec -- go build -tags desktop_evidence -o dist/kitchen-pass-native-smoke.exe .
mise exec -- node scripts/native-smoke.mjs dist/kitchen-pass-native-smoke.exe docs/evidence/native
```

`desktop_evidence` 只用于离线测试，会为本次 WebView2 进程打开本机调试端口。普通构建与发布脚本不使用该标签。

| 验收 | 状态 | 证据 |
|---|---|---|
| Go 全仓测试与 vet | VERIFIED | 上述 Go 命令，真实临时 SQLite 与本地测试 HTTP/TLS 服务 |
| Chromium 五页、输入交互、SSE、失败反馈、脱敏 | VERIFIED | `internal/gui/uitest/ui.test.mjs`（API 契约替身） |
| Feed 生成与无效版本/资产拒绝 | VERIFIED | `build/release.test.mjs` |
| 实际 Go 二进制 HTTP、四工具 MCP、发送审批拒绝、端口重绑、退出 | VERIFIED | `scripts/smoke.mjs`，无真实外发 |
| Windows Wails WebView2 五页、主题持久化、真实审批卡片与拒绝、二次启动唤醒 | VERIFIED | `scripts/native-smoke.mjs`、[原生截图](evidence/native/)；离线测试数据 |
| Windows 关窗驻留、呼出、正常退出 | VERIFIED | `internal/desktop/smoke/main.go`；实际 WebView2 窗口 |
| Windows 发布构建 0.1.0 与离线烟测 | VERIFIED | `dist/kitchen-pass-windows-amd64.exe`（本地生成，不入 Git） |
| GitHub Release 工作流 | INCONCLUSIVE | 配置从 `mise.toml` 安装 Go/Node，并运行 Go、vet、Windows Chromium 和 Feed 测试；未推送标签或执行流水线 |
| Windows ARM64 原生编译、macOS ARM64 headless 交叉编译 | VERIFIED | `GOOS=windows GOARCH=arm64 CGO_ENABLED=0 mise exec -- go build -o <temp.exe> .`；`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 mise exec -- go build -tags headless -o <temp> .` |
| Mac 原生界面、签名及安装包热更新实机 | INCONCLUSIVE | 当前运行环境只有 Windows；不将交叉编译等同实机确认 |
| 真实飞书应用凭证、群权限、文档接入、Bot 对话 | INCONCLUSIVE | 未取得专门的联调应用和群授权；没有发送真实消息 |
| 真实本机 T3 MCP 发现 | VERIFIED（发现），INCONCLUSIVE（鉴权） | 临时数据目录中的开发构建运行 `POST /api/health/recheck`，真实发现本机端口 3773，三次直接 HTTP 连接均返回 T3 MCP HTTP 401；未获取或打印凭据 |
| T3 自动只读查证及跨设备执行 | NOT VERIFIED | 当前 T3 的权限模型未提供可证明的强制只读执行接缝；主动拒绝 |
| Windows 原生确认按钮（拒绝、接受、取消） | VERIFIED | `mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke`；真实 Win32 测试窗口默认按钮为 No，接受/拒绝/取消均有正确返回。仅测试本进程模拟确认，不连接消息或更新业务；[原始输出](evidence/native-confirm-results.txt) |
| 系统通知实际投递、真实批准外发与升级安装 | INCONCLUSIVE | 原生确认本身已实测；没有实际发送通知、外部消息或安装更新 |
| Race detector | INCONCLUSIVE | 当前 Windows 未配置 CGO C 编译器 |

## 与设计的差异及限制

- T3 源码实证：`packages/contracts/src/providerPolicy.ts` 区分 `RuntimeMode` 与 `ProviderSandboxMode`，`McpToolAccess.ts` 的只读客户端不允许启动执行线程，Claude 适配器测试表明 `approval-required` 并不保证 `read-only`。因此当前实现仅探测 T3 MCP，并在被动协作中记录拒绝原因，而不使用提示词伪造隔离能力，也不从群消息触发跨设备执行。以后只有接入能实际强制本地只读的 Runner 才可开启自动查证。当前未集成 T3 OAuth 登录流程；如用户已通过受信任流程获得本机 MCP 凭据，可由 `KITCHEN_PASS_T3_MCP_TOKEN` 环境变量显式注入，仅用于 loopback 健康探测，不写入配置或日志。
- MCP 的发起与回复需要本机原生确认，离线或无原生确认窗口时拒绝发送。已知团队身份和群白名单是额外限制，不替代审批。长连接收到人类在已有话题中未提及 Bot 的消息时，只记录并重置轮次。
- 管理面与 MCP 仅绑定 loopback。未认证的 LAN 访问和无人确认自动安装暂不开放。更新安装前确认版本，忙碌时拒绝直接安装。
- 本地 HTTP 同源检查用于防跨站，不是同机进程身份认证。外发与更新安装的正向授权必须经本机原生对话框；仍应信任本机操作者及系统权限，不把该应用部署成远程服务。
- SQLite 保存去重与话题状态；内存等待队列在异常退出后不重放。真实平台事件时序、Bot 对 Bot 可见性、网络断线及 Mac 原生签名仍需专门环境验收。
- Windows 使用原生标题栏。系统桌面通知已接入 Wails 的原生通知服务，默认关闭且不显示外部正文，实际操作系统权限和投递未实测。OAuth 个人授权、记忆窗口尺寸/页面、远程 Web 模式、自动设备路由以及 P1 外观增强没有完整落地；不能将本次开发标为全部设计需求已通过。
- 原生 WebView2 烟测在退出时出现 Chromium `Failed to unregister class Chrome_WidgetWin_0. Error = 1412` 日志，应用退出码为 0。该日志尚未在不同 WebView2 版本复核。

主控工作轨迹见 [decisions.tsv](../decisions.tsv)。原始测试输出见 [test-results.txt](evidence/test-results.txt) 与 [native-results.txt](evidence/native-results.txt)。[契约替身截图](evidence/contract/) 使用明确的本地测试数据，与真实原生离线截图分开保存。

## 独立评审及处理

Gemini 4 Neon High 在 `546ac96` 独立复跑 Go 全包、vet、Node 三项测试和实际离线 smoke，均通过，并检查了原生截图。GPT-6.2 Sol 进行注释与简洁性评审。主控逐项处理发现：

| 发现 | 处理 | 复验证据 |
|---|---|---|
| 高：限量话题历史返回最早消息 | 按降序请求最近消息，再反转为时间正序 | `internal/feishu/client_test.go`，包含还有更旧分页的场景 |
| 高：Windows `.old` 残留阻塞升级 | 每次替换前重试安全清理，仍锁定时明确失败 | `internal/update/install_windows_test.go` |
| 高：T3 错误被执行限制覆盖 | 不可用时显示真实错误；支持显式 Bearer 环境变量 | `internal/app/services_test.go`，本机实际 HTTP 401 |
| 高：HTTP Origin 不足以证明用户批准 | 正向发送与安装使用原生确认；无原生窗口拒绝 | `internal/gui/approval_api_test.go`、离线 smoke、`07-approval.png` |
| 中：主动发送本地映射缺失与回复时间不刷新 | 保留群名、参与者、活动状态；回复只刷新活动时间 | `internal/app/collaboration_test.go` |
| 中：更新状态及忙碌提示失配 | 补充状态、开发构建禁用检查、手动发布页链接及明确忙碌提示 | Chromium UI 测试；真实更新安装未试 |
| 中：文本普通标点被 HTML 转义 | 仅转义尖括号；人名及提及 ID 明确呈现 | `internal/app/collaboration_test.go`；真实飞书显示仍待确认 |
| 中：托盘与 HTTP 配置并发；退出缺少提示 | 统一配置事务入口；托盘通过 SSE 提示退出冲突 | Go API 测试及原生窗口测试；活跃任务退出弹窗未实机演练 |
| 中：飞书 WS 显式 443；群机器人接口 | TLS bootstrap 允许标准端口 443 | `internal/feishu/listener_test.go`；群机器人接口真实权限和路径未确认 |
| 低：界面与文档细节 | 去除伪窗控、修正 T3 路径、导出 JSON 文件、MCP 会话数，清理重复注释/死选择器 | UI 与原生复验；Wails 外部链接是否始终打开系统浏览器待实机确认 |
| 低：审计轨迹不完整 | 增加本记录、原生及替身截图、复跑日志、二次实例唤醒和准确的关窗烟测命令 | 本文件、`decisions.tsv`、`scripts/native-smoke.mjs` |

## 最终复核补充

Gemini 4 Neon High 对 `5a64cc6` 独立复跑 Go、vet、Node、离线烟测，均通过，但发现 Windows 原生确认的阻断：Wails beta.24 的 Question 回调只比较 `Yes`/`No` 英文标签，中文标签无法触发任何回调，默认焦点错误。该版本的复核结论为 NOT VERIFIED，不能作为最终验收通过。

- Windows 改用 Win32 `MessageBox` 的数值结果和 `MB_DEFBUTTON2`，不依赖本地化标签；真实测试窗口验证 No、Yes、默认焦点及取消后不重复弹框，见 [native-confirm-results.txt](evidence/native-confirm-results.txt)。仅操作独立烟测进程内的指定测试窗口。
- macOS 确认窗口互斥保持到实际关闭回调，而非 HTTP 请求取消，仍待 macOS 实机验证。关联 MacBook Pro 环境未响应。
- 更新安装在原生确认前及确认后均检查忙碌状态；护栏提及标签不再为空，历史中本机 Bot 缺少姓名时回退配置名称。
- 飞书连接测试和同步团队仍串行持有配置事务锁以避免凭证或群配置在应用结果时变化，可能延迟其他设置操作，保留为已知低优先级权衡。
- 所有 Go、vet、Node 与 Windows 发布构建离线烟测重新通过，最终产物校验值见 [test-results.txt](evidence/test-results.txt) 的原生确认修复后回归。

- 第三次独立复核由 Gemini 4 Neon High 在 `7f337e3` 完成，结论 VERIFIED。独立复跑 `go test -v -count=1 ./internal/desktop ./internal/gui` 和 `go run -tags desktop_smoke ./internal/desktop/smoke` 均退出 0，真实原生确认的 Yes、No、默认拒绝及取消测试通过，未发现新 Windows 阻断。
- macOS 静态复核发现，Wails Sheet 若通过非按钮方式关闭且未派发回调，可能持续保持确认互斥直到应用重启；仍需 macOS 实机复验。该情形不会授权外发或安装。

测试期间未发送真实飞书消息、未修改用户开机启动项、未执行真实更新安装，也未推送代码或触发发布。
