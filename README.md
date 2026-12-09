# Kitchen Pass

面向小型研发团队的轻量跨平台桌面托盘应用（**Go 1.26+ · Wails v3**）。将**飞书话题群**升级为 `[你, 你的 AI, 同事, 同事的 AI]` 四方透明协作会议室，彻底告别在聊天软件与编辑器之间反复复制粘贴的“人肉传话”。

> **无用户体系 · 无需登录 · 本地单进程运行** — 界面与交互体验深度参考 [Magpie](https://github.com/yetone/magpie)。

---

## 当前开发状态与运行

已实现 Go/Wails 桌面壳、五页正式界面、SQLite、飞书 SDK 接入、四工具 HTTP MCP、协作状态机及更新与构建模块。Windows 原生窗口、离线完整程序和自动测试已通过。详细验证与差异以 [开发验收记录](docs/ACCEPTANCE.md) 为准，以下核心特性与工作原理描述的是设计目标。

**重要限制：** 当前 T3 MCP 不具备可验证的强制只读执行能力，因此不自动执行飞书群消息或跨设备任务。MCP 外发和安装更新需要本机原生确认，未认证局域网访问不开放。真实团队飞书及 macOS 实机联调尚未完成。

开发运行（Go 1.26.10、Node 24.23.0 由 mise 固定）：

```bash
mise install
mise exec -- go run .
```

Windows 离线验收运行：

```bash
mise exec -- go build -o dist/kitchen-pass-dev.exe .
mise exec -- node scripts/smoke.mjs dist/kitchen-pass-dev.exe
```

生成 Windows 正式构建（仅本地，不触发发布）：

```bash
mise exec -- node build/release.mjs build windows amd64 0.1.0
```

## 核心特性（设计目标）

- **单进程三合一**：一个轻量原生托盘进程同时承载「可视化配置界面 + 飞书 WebSocket 长连接监听 + 本地 Streamable HTTP MCP 端点（`127.0.0.1:18900/mcp`）」。
- **T3 Code 一等公民**：自动探测本机 `~/.t3/serverRuntimeState`，复用话题上下文执行**严格只读**查证，并借助 T3 原生 `Linked Environments` 自主跨设备收集信息；同时预留 `AgentRunner` 接口用于后续接入 ACP / CLI。
- **四方透明与防失控护栏**：
  - 5 层硬过滤（免打扰/仅 MCP、群白名单、防自激、仅响应 `@我`、`message_id` 去重），噪声事件 0 Token 消耗；
  - 连续 Bot 自动互聊轮次护栏（默认 4 轮自动暂停并 `@双方人类` 拍板，人类随时插话即重置计数）；
  - **完整模式 / 仅发起模式（仅 MCP）**一键切换，防止多台设备争抢同一飞书 Bot 长连接。
- **安全与团队协作**：个人 `App ID` / `App Secret` 仅存于本机 `secrets.json`（`0600`），支持一键导出/导入自动脱敏的团队通讯录与群白名单 JSON。
- **原生桌面与 GitHub 自动更新**：关窗缩进托盘/菜单栏、右键退出、单实例锁、开机自启、优雅退出检查，以及基于 **GitHub Releases + SHA-256 校验** 的跨平台原地热更新（macOS `RENAME_SWAP` / Windows `MoveFileEx`）。

---

## 工作原理

1. 在本地 T3 Code 中通过 Kitchen Pass 的 HTTP MCP 工具（`feishu_ask_colleague`）直接 `@同事`，自动在飞书协作群开启独立话题并 `@同事-AI`。
2. 对方本机常驻的 Kitchen Pass 收到飞书 WebSocket 推送后，异步调起其本地 T3 Code 只读查证代码库/文档并回复到同一话题。
3. 双方人类在电脑或手机飞书中全程可见，随时插话补充或拍板；对话收敛后一句话拉回结论（`feishu_read_thread`）继续开发。

---

## 文档与原型

- **产品与功能设计**：[docs/DESIGN.md](docs/DESIGN.md)
- **完整技术设计文档**：[docs/TECH-DESIGN.md](docs/TECH-DESIGN.md)
- **UI / 交互 / 动效规范**：[docs/UI-ANALYSIS.md](docs/UI-ANALYSIS.md)
- **可交互前端原型**：[prototype/index.html](prototype/index.html)（直接用浏览器打开即可预览全部 5 个页面、浅/深主题、弹出菜单、配置弹窗、表格与托盘面板）

---

## 开源协议

本项目基于 [MIT License](LICENSE) 开源。
