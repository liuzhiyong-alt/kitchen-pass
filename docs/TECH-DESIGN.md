# Kitchen Pass 完整技术设计文档

> **文档状态**：已对齐确认版 UI 原型（[prototype/index.html](../prototype/index.html)）、UI 规范（[UI-ANALYSIS.md](./UI-ANALYSIS.md)）与产品设计（[DESIGN.md](./DESIGN.md)），可直接作为 Phase 1 工程实现蓝本。  
> **实现状态**：本文件保留原始目标设计。已实现内容、验证证据、T3 强制只读能力限制、外发原生确认和暂未开放的 LAN/自动安装功能，见 [开发验收记录](ACCEPTANCE.md)。
> **核心定位**：面向小型研发团队（5 人左右）的跨平台轻量桌面托盘应用。**无用户体系、无需登录**，单进程整合「Wails v3 桌面界面 + 飞书长连接监听 + 本地 Streamable HTTP MCP + T3 Code 执行桥接 + 自动检测与原地热更新」，整体工程架构深度参考 **Magpie**。

---

## 1. 总体架构与设计原则

### 1.1 第一性原理与硬约束
1. **单进程多角色**：一个 Go 单二进制进程同时承担桌面托盘壳、本地 HTTP API + SSE 实时推送、本地 Streamable HTTP MCP Server（默认 `127.0.0.1:18900/mcp`）、飞书 WebSocket 长连接监听与自动更新器。
2. **无用户体系、零登录**：不设云端账号、不设中心服务器；每位成员仅在本机保存自己的飞书自建应用凭证（`secrets.json`），团队通讯录通过脱敏 JSON 互相导入导出。
3. **前后端彻底解耦（参考 Magpie）**：前端采用 `//go:embed` 内嵌零构建静态资源（原生 HTML/CSS/JS），与 Go 后端之间全部走本地 HTTP `/api/*` 与 `/api/events`（SSE），不强绑定 Wails JS Binding，天然支持桌面窗口与可选浏览器访问复用同一套页面。
4. **严格只读与防失控**：被动响应飞书群 `@我` 时，强制给本地 T3 Code 注入只读协作约束，并由桥接引擎在进程内执行 5 层硬过滤、单话题串行队列与连续 Bot 轮次护栏。

### 1.2 单进程系统拓扑

```mermaid
flowchart TB
    subgraph Clients["本地 AI 开发工具（多窗口共享）"]
        T3["T3 Code / Codex / Claude / PI"]
    end

    subgraph KP["Kitchen Pass 单进程（Go 1.26+ · Wails v3）"]
        Shell["桌面壳 & 原生托盘<br/>单实例锁 · 关窗驻留 · 开机自启 · 优雅退出"]
        HTTP["本地 HTTP Server (127.0.0.1:18900)<br/>/ (Embed UI) · /api/* · /api/events (SSE) · /mcp"]
        Bridge["核心编排引擎 (internal/bridge)<br/>5层过滤 · 话题串行队列 · 轮次护栏 · 状态机"]
        Feishu["飞书接入层 (internal/feishu)<br/>WebSocket 长连接 · OpenAPI · 云文档抽取"]
        Runner["AgentRunner 抽象 (internal/runner)<br/>V1: T3CodeRunner · V2 预留: ACP / CLI"]
        Updater["自动更新器 (internal/update)<br/>Feed 检测 · SHA-256 校验 · 原地原子替换"]
        Store[("本地持久化<br/>config.json · secrets.json · kitchen-pass.db")]
    end

    subgraph LocalT3["本机 T3 Code Server"]
        T3State["~/.t3/serverRuntimeState"]
        T3MCP["http://127.0.0.1:<port>/mcp<br/>t3_thread_launch / send / wait / read"]
    end

    subgraph External["外部服务"]
        FS["飞书开放平台 (WS + OpenAPI)"]
        Rel["Release Feed (GitHub Releases / 静态 JSON)"]
    end

    T3 -->|"Streamable HTTP MCP"| HTTP
    Shell -->|"WebView 加载"| HTTP
    HTTP --> Bridge
    HTTP --> Updater
    FS <-->|"WebSocket / OpenAPI"| Feishu
    Feishu --> Bridge
    Bridge <--> Store
    Bridge --> Runner
    Runner -.->|"读取端口"| T3State
    Runner -->|"HTTP JSON-RPC"| T3MCP
    Updater -->|"GET latest.json & 下载包"| Rel
```

---

## 2. 技术栈与核心依赖

| 层级 | 选型 | 理由（对齐 Magpie 工程实践） |
|---|---|---|
| 语言与运行时 | **Go 1.26+** | 与 Magpie 保持一致（`go 1.26`），单二进制交付、goroutine 天然契合飞书 3 秒异步响应、跨平台编译简单 |
| 桌面壳与托盘 | **Wails v3** (`github.com/wailsapp/wails/v3`) | 原生 WebView（macOS WebKit / Windows WebView2）+ 原生菜单栏/系统托盘，包体约 15–25MB |
| 前端界面 | **原生 HTML/CSS/JS + `//go:embed`** | 像素级复刻 [UI-ANALYSIS.md](./UI-ANALYSIS.md) 与 [prototype/index.html](../prototype/index.html)，零 Node/Webpack 构建负担 |
| 飞书 SDK | **`github.com/larksuite/oapi-sdk-go/v3`** | 官方支持 WebSocket 长连接（`larkws.NewClient`），自动维护 `tenant_access_token` |
| 本地数据库 | **`modernc.org/sqlite`**（纯 Go，零 CGO） | 跨平台交叉编译无痛，存储话题映射、消息去重、活动日志、MCP 调用记录 |
| 系统调用 | **`golang.org/x/sys/unix` & `windows`** | macOS `RenamexNp(RENAME_SWAP)`、Windows `MoveFileEx`、文件锁与注册表自启 |

---

## 3. 数据模型与本地存储设计

### 3.1 配置目录与文件分离（参考 Magpie 安全隔离）
- **macOS**：`~/Library/Application Support/kitchen-pass/`
- **Windows**：`%APPDATA%\kitchen-pass\`
- **便携模式（可选）**：若可执行文件同目录存在 `.portable` 文件，则数据目录指向同级 `data/` 目录。

| 文件 | 权限 | 内容 | 脱敏导出 |
|---|---|---|---|
| `config.json` | `0644` | 运行模式（`full` / `mcp-only`）、监听开关、MCP 监听地址与端口、协作群白名单、团队通讯录、防失控护栏参数、提示词模板、外观与导航偏好、更新设置 | ✅ 导出团队共享字段 |
| `secrets.json` | `0600` | 飞书 `app_id`、`app_secret`、可选的 `user_access_token` / `refresh_token` | ❌ 永不导出 |
| `kitchen-pass.db` | `0600` | SQLite（WAL 模式）：话题映射、消息去重、对话轮次摘要、MCP 调用日志 | ❌ 仅本机 |
| `update-state.json` | `0644` | 上次检测时间、已下载暂存包路径、用户隐藏更新胶囊的截止时间（默认 3 天） | ❌ 仅本机 |

### 3.2 `config.json` 核心数据结构（Go Struct）

```go
type Config struct {
    Version      int            `json:"version"`
    Mode         string         `json:"mode"`          // "full" | "mcp-only"
    Listening    bool           `json:"listening"`     // 飞书监听总开关（免打扰时为 false）
    MCP          MCPConfig      `json:"mcp"`
    Feishu       FeishuConfig   `json:"feishu"`
    Runner       RunnerConfig   `json:"runner"`
    Guard        GuardConfig    `json:"guard"`
    UI           UIConfig       `json:"ui"`
    Update       UpdateConfig   `json:"update"`
}

type MCPConfig struct {
    Bind string `json:"bind"` // "127.0.0.1" | "0.0.0.0"
    Port int    `json:"port"` // 默认 18900
}

type FeishuConfig struct {
    BotName       string        `json:"bot_name"`
    BotOpenID     string        `json:"bot_open_id"`
    AllowedGroups []GroupEntry  `json:"allowed_groups"`
    Colleagues    []Colleague   `json:"colleagues"`
}

type GuardConfig struct {
    MaxBotTurns    int    `json:"max_bot_turns"`    // 默认 4
    TimeoutSeconds int    `json:"timeout_seconds"`  // 默认 300
    SystemPrompt   string `json:"system_prompt"`
}

type UpdateConfig struct {
    AutoCheck     bool   `json:"auto_check"`     // 默认 true（每 6 小时）
    AutoDownload  bool   `json:"auto_download"`  // 默认 true（后台静默下载）
    AutoRestart   bool   `json:"auto_restart"`   // 默认 false（空闲自动重启）
    MirrorPrefix  string `json:"mirror_prefix"`  // 可选：国内 GitHub 下载加速镜像前缀
    CustomFeedURL string `json:"custom_feed_url"`// 可选：团队内网自定义 Feed 地址
}
```

### 3.3 SQLite 核心表结构（DDL）

开启 `PRAGMA journal_mode=WAL; PRAGMA busy_timeout=5000;` 保证并发读写不锁库：

```sql
-- 1. 飞书话题与本地 T3 Thread 映射表
CREATE TABLE IF NOT EXISTS thread_mappings (
    feishu_thread_id      TEXT PRIMARY KEY,
    chat_id               TEXT NOT NULL,
    chat_name             TEXT NOT NULL DEFAULT '',
    root_message_id       TEXT NOT NULL,
    topic_title           TEXT NOT NULL,
    participants_summary  TEXT NOT NULL DEFAULT '',
    t3_thread_id          TEXT NOT NULL DEFAULT '',
    consecutive_bot_turns INTEGER NOT NULL DEFAULT 0,
    last_duration_ms      INTEGER NOT NULL DEFAULT 0,
    status                TEXT NOT NULL DEFAULT 'active', -- active | escalated | paused | done | error
    created_at            INTEGER NOT NULL,
    updated_at            INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_thread_status_updated ON thread_mappings(status, updated_at DESC);

-- 2. 飞书消息严格去重表（防 WebSocket 断线重推）
CREATE TABLE IF NOT EXISTS processed_messages (
    message_id       TEXT PRIMARY KEY,
    feishu_thread_id TEXT NOT NULL,
    sender_type      TEXT NOT NULL, -- user | app
    sender_id        TEXT NOT NULL,
    processed_at     INTEGER NOT NULL
);

-- 3. 话题对话轮次明细表（驱动 UI「话题」页行内展开与四方角色渲染）
CREATE TABLE IF NOT EXISTS topic_messages (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    feishu_thread_id TEXT NOT NULL,
    feishu_msg_id    TEXT NOT NULL DEFAULT '',
    role             TEXT NOT NULL, -- self-human | peer-human | self-ai | peer-ai | guard
    sender_name      TEXT NOT NULL,
    content          TEXT NOT NULL,
    created_at       INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_topic_msgs_thread ON topic_messages(feishu_thread_id, id ASC);

-- 4. 本地 HTTP MCP 调用审计日志（驱动 UI「MCP 服务」页最近调用）
CREATE TABLE IF NOT EXISTS mcp_call_logs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    client_name TEXT NOT NULL DEFAULT 't3-code',
    tool_name   TEXT NOT NULL,
    summary     TEXT NOT NULL DEFAULT '',
    status_code INTEGER NOT NULL,
    duration_ms INTEGER NOT NULL,
    created_at  INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_mcp_logs_created ON mcp_call_logs(created_at DESC);
```

---

## 4. 前后端通信与 HTTP API 契约（对应确认版 5 大页面）

所有前端界面与 Go 后端通过同源本地 HTTP 通信（默认 `http://127.0.0.1:18900`），避免跨语言序列化胶水代码；状态变化由 `/api/events`（SSE）实时推送到前端。

### 4.1 REST API 清单

| 页面模块 | 方法与路径 | 作用 |
|---|---|---|
| **总览 & 托盘** | `GET /api/overview` | 返回飞书长连接状态/延迟、T3 探测端口与 Linked Environments 数量、MCP 端点与会话数、今日统计（话题数/平均首响/拦截噪声数）、待拍板数 |
| **总览 & 托盘** | `POST /api/listen` | 切换 `listening`（暂停/恢复免打扰）与 `mode`（`full` / `mcp-only`），即时生效并推送 SSE |
| **总览 & 托盘** | `POST /api/health/recheck` | 手动重新探测飞书连通性与本机 T3 Code Server 状态 |
| **话题** | `GET /api/topics` | 支持 `?status=&group=&q=&sort=turns\|duration&dir=asc\|desc`，驱动列表与可排序表格视图 |
| **话题** | `GET /api/topics/{id}/messages` | 返回指定话题的四方角色对话明细，驱动行内手风琴展开 |
| **话题** | `POST /api/topics/{id}/reset-turns` | 将 `consecutive_bot_turns` 重置为 `0`，状态切回 `active` |
| **话题** | `POST /api/topics/{id}/pause` | 切换单个话题的自动回复开关（`paused` ↔ `active`） |
| **飞书与团队** | `GET /api/feishu` | 返回脱敏后的应用信息（`app_id`、是否已填 secret、`bot_name`/`bot_open_id`）、协作群列表、团队通讯录、OAuth 状态 |
| **飞书与团队** | `PUT /api/feishu/credentials` | 保存 `app_id` / `app_secret` 到 `secrets.json`（0600）与 `bot_name` 到 `config.json` |
| **飞书与团队** | `POST /api/feishu/test` | 使用凭证向飞书验证，自动拉取自身 `bot_open_id`、已加入群列表与权限校验结果 |
| **飞书与团队** | `PUT /api/feishu/groups/{chat_id}` | 开关指定协作群的白名单监听状态 |
| **飞书与团队** | `POST /api/feishu/team` / `DELETE /api/feishu/team/{id}` | 新增/编辑/删除团队成员映射；支持 `POST /api/feishu/team/sync` 从协作群拉取 |
| **飞书与团队** | `GET /api/feishu/team/export` / `POST /api/feishu/team/import` | 导出/导入自动脱敏的团队配置 JSON（绝不包含 `secrets.json`） |
| **MCP 服务** | `GET /api/mcp/status` | 返回监听范围、端点地址、已注册 4 个工具清单及最近 50 条调用日志 |
| **MCP 服务** | `PUT /api/mcp/config` | 修改绑定范围（`127.0.0.1` / 局域网）与端口并平滑重启监听 |
| **设置** | `GET /api/settings` / `PUT /api/settings` | 读写执行后端覆盖、最大自动轮次、单次超时、系统提示词、外观/导航/开机自启/减少动效/退出检查 |
| **自动更新** | `GET /api/update/status` | 返回当前版本号、更新状态机（`checking`/`latest`/`found`/`downloading`/`ready`/`error`）、新版本信息、下载进度与隐藏状态 |
| **自动更新** | `POST /api/update/check` | 手动立即检测新版本 |
| **自动更新** | `POST /api/update/download` | 触发下载（当关闭自动下载时使用） |
| **自动更新** | `POST /api/update/apply` | 触发安装并重启（支持 `{"force": false}` 空闲等待或 `{"force": true}` 立即重启） |
| **自动更新** | `POST /api/update/dismiss` | 隐藏顶部「更新」胶囊 3 天（参考 Magpie `updateHide`） |
| **应用控制** | `POST /api/app/quit` | 检查活跃话题数；若存在进行中任务且开启退出检查，返回 `409 Conflict` + 活跃话题列表供前端弹窗确认；带 `?force=1` 或 `?drain=1` 执行退出 |

### 4.2 SSE 实时事件流（`GET /api/events`）
前端加载后建立单条 `EventSource("/api/events")`，服务端推送轻量化 JSON 事件，驱动界面局部无闪烁刷新：
- `status.changed`：飞书 WS 连接状态、监听开关、运行模式或 T3 探测状态变化；
- `topic.updated`：新话题到达、某话题状态/轮次/消息更新；
- `mcp.called`：本地 MCP 刚处理完一次工具调用；
- `update.changed`：发现新版本、下载进度百分比变化、已就绪等待重启；
- `app.draining`：进入优雅退出等待状态。

---

## 5. 核心协作引擎与防失控状态机（`internal/bridge`）

### 5.1 飞书长连接与 3 秒快速返回原则
1. 使用 `larkws.NewClient(appID, appSecret, larkws.WithEventHandler(dispatcher))` 建立长连接，仅在 `mode == "full"` 时启动；切换到 `mcp-only` 时立刻 `cancel()` 断开长连接，彻底避免多台设备（如 MacBook 与 24h Windows）争抢同一 `App ID` 的事件推送。
2. `OnP2MessageReceiveV1` 回调**严禁阻塞**：在 `<50ms` 内完成 5 层硬过滤与去重入库，随后将任务投递到该 `feishu_thread_id` 对应的 goroutine 串行队列并立即返回 `nil`。

### 5.2 5 层硬过滤与防死循环流水线

```text
收到 im.message.receive_v1
  ├─ [过滤 1] mode != "full" 或 listening == false             → 丢弃（噪声计数 +1）
  ├─ [过滤 2] chat_id 不在 allowed_groups 启用白名单中          → 丢弃
  ├─ [过滤 3] sender.sender_id == 自身 bot_open_id             → 丢弃（防自激）
  ├─ [过滤 4] mentions 不含自身 bot_open_id，或为 @all          → 丢弃（0 Token 消耗）
  ├─ [过滤 5] processed_messages 表已存在该 message_id          → 丢弃（防重推）
  └─ 入库去重并立即返回 nil → 投入按 feishu_thread_id 隔离的串行 Worker：
        1. 若发送者为人类（sender_type == "user"）：
           重置 consecutive_bot_turns = 0，状态置 active。
        2. 若发送者为其他 Bot（sender_type == "app"）：
           检查 consecutive_bot_turns >= guard.max_bot_turns（默认 4）：
             - 若达上限：状态置 escalated，往飞书同话题发送护栏消息并 @双方人类 拍板，结束。
             - 若未达上限：consecutive_bot_turns + 1。
        3. 拉取飞书该话题增量历史（区分人/AI），若含飞书云文档链接则调用文档抽取器获取正文。
        4. 调用 AgentRunner.RunTurn(ctxWithTimeout, req) 执行只读查证。
        5. 将回复发回同一飞书 thread_id，写入 topic_messages，推送 SSE `topic.updated`。
```

---

## 6. T3 Code 执行后端（`internal/runner`）与 MCP 服务端（`internal/mcpserver`）

### 6.1 `AgentRunner` 接口抽象
```go
type AgentRunner interface {
    Name() string
    HealthCheck(ctx context.Context) RunnerHealth
    RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error)
}
```
- **V1 实现**：`T3CodeRunner`（直连本机 T3 Code Streamable HTTP MCP）。
- **V2 预留**：`ACPRunner`（stdio JSON-RPC）与 `CLITemplateRunner`（命令模板适配其他工具）。

### 6.2 `T3CodeRunner` 服务发现与协议细节（基于 T3 Code 源码）
1. **自动探测**：读取本机 T3 Code 的 `serverRuntimeState` 文件（字段：`version`, `pid`, `port`, `origin`, `startedAt`, `serverVersion`），校验 PID 存活后探测 `<origin>/mcp`；若用户在设置页填写了覆盖地址则优先使用覆盖值。
2. **Streamable HTTP MCP 会话**：
   - 请求 `POST <origin>/mcp`，携带 Header：
     - `Content-Type: application/json`
     - `Accept: application/json, text/event-stream`
     - `mcp-protocol-version: 2025-06-18`
     - `mcp-session-id`（首包 `initialize` 响应头返回后复用）
   - 兼容解析 `application/json` 单包与 `text/event-stream`（SSE `data:` 帧）。
3. **4 步对话复用**：
   - 首次收到某 `feishu_thread_id` → 调 `t3_thread_launch`（标题 `[飞书协作] <摘要>`，注入只读铁律 + Linked Environments 跨设备查证指令），将 `t3_thread_id` 持久化到 `thread_mappings`；
   - 同话题后续追问或人类插话 → 查表复用 `t3_thread_id`，调 `t3_thread_send` 发送增量消息；
   - 等待完成 → 调 `t3_thread_wait`（受 `guard.timeout_seconds` 超时控制）；
   - 获取回复 → 调 `t3_thread_read` 提取最新一条 `assistant_message`。

### 6.3 本地 Streamable HTTP MCP Server（`/mcp`）
暴露 4 个极简工具给本地 T3 Code / 其他 AI 客户端多窗口共享调用：
1. `feishu_list_colleagues`：无参，返回团队通讯录、别名、`bot_open_id` 及白名单群状态。
2. `feishu_ask_colleague`：入参 `colleagues[]`, `title`, `question`, `doc_urls?`, `chat_id?`；自动拼装飞书 `<at user_id="ou_xxx">` 开启新话题，返回 `feishu_thread_id` 与飞书链接。
3. `feishu_read_thread`：入参 `thread_id`, `limit?`；返回带 `[同事-姓名]` / `[AI-机器人名]` 清晰标注的完整话题记录。
4. `feishu_reply_thread`：入参 `thread_id`, `content`, `mention_colleagues?`, `mention_humans?`；往已有话题追问或发总结。

---

## 7. 基于 GitHub 原生能力的自动检测与原地热更新方案（参考 Magpie）

本模块直接复刻 Magpie `internal/update/` + `internal/gui/update.go` + `update_wait.go` 的工程实践，**完全基于 GitHub 免费原生能力（GitHub Actions + GitHub Releases），无需自建服务器、无需登录、无用户体系**。

### 7.1 GitHub Actions 自动化发布与零限流 Feed 设计
1. **推送 Tag 即自动发版（`.github/workflows/release.yml`）**：
   - 触发条件：推送 `v*` 语义化标签（如 `git tag v0.2.0 && git push origin v0.2.0`）。
   - 多端矩阵构建：
     - `macos-latest` 构建 `kitchen-pass-darwin-arm64.zip`（与可选 `darwin-amd64.zip`），打包标准 `.app` Bundle；
     - `windows-latest` 构建 `kitchen-pass-windows-amd64.exe`（与可选 `windows-arm64.exe`）。
   - 自动生成校验清单与 Feed：Workflow 计算所有产物的 `SHA-256` 与文件字节数，生成 `checksums.txt` 与 `latest.json`，通过 `softprops/action-gh-release`（或 `gh release create`）随二进制资产一并上传到 GitHub Release，同时开启 GitHub 原生 `generate_release_notes: true` 自动生成更新日志。
   - 可选供应链证明：使用 GitHub 原生 `actions/attest-build-provenance` 为发版产物生成 Sigstore 构建溯源证明。

2. **零 API 限流的版本发现（核心工程技巧）**：
   - **主地址（零限流）**：客户端直接请求 GitHub Releases 永久重定向地址：  
     `https://github.com/<owner>/<repo>/releases/latest/download/latest.json`  
     （走 GitHub 静态文件下载通道，**不消耗 GitHub REST API 未认证 60 次/小时的限额**，且自动跟随 `302` 指向最新 Release 的 `latest.json`。）
   - **备用回退**：若 `latest.json` 缺失，自动回退请求 `https://api.github.com/repos/<owner>/<repo>/releases/latest` 解析 `tag_name`、`body` 与 `assets[].browser_download_url`（支持 `ETag` / `If-None-Match` 条件请求，304 不计限额）。
   - **国内网络友好**：下载 `latest.json` 与二进制资产时，均支持在「设置 → 更新」中配置自定义代理或 GitHub 加速镜像前缀（`mirror_prefix`），并支持通过 `KITCHEN_PASS_UPDATE_FEED` 环境变量覆盖以便本地测试。

```json
{
  "version": "0.2.0",
  "notes": "### 更新内容\n- 新增话题表格排序\n- 优化飞书长连接重连退避",
  "url": "https://github.com/<owner>/kitchen-pass/releases/tag/v0.2.0",
  "assets": {
    "kitchen-pass-darwin-arm64.zip": {
      "url": "https://github.com/<owner>/kitchen-pass/releases/download/v0.2.0/kitchen-pass-darwin-arm64.zip",
      "size": 19482112,
      "sha256": "e3b0c44298fc1c149afbf4c8996fb924..."
    },
    "kitchen-pass-windows-amd64.exe": {
      "url": "https://github.com/<owner>/kitchen-pass/releases/download/v0.2.0/kitchen-pass-windows-amd64.exe",
      "size": 18204160,
      "sha256": "8f434346648f6b96df89dda901c5176b..."
    }
  }
}
```

### 7.2 更新状态机与防打扰策略
```text
source (源码开发构建，不触发更新)
idle ──(启动 / 每 6h 定时器 / 手动点击检查)──▶ checking
  ├─ 无新版本 ──────────────────────────────▶ latest
  ├─ 无法自替换（如 macOS 从 DMG 只读卷运行）──▶ available（引导跳转 Release 页）
  ├─ 发现新版本（AutoDownload=false）────────▶ found（顶栏显示「↑ 更新」胶囊，点击再下载）
  └─ 发现新版本（AutoDownload=true）─────────▶ downloading（实时推送进度 bytes/total）
        ├─ 校验失败 / 网络中断 ──────────────▶ error（保留可重试状态）
        └─ SHA-256 校验通过 ─────────────────▶ ready（顶栏胶囊变「重启以更新」）
```
- **防打扰隐藏**：顶栏「↑ 更新」胶囊右上角提供悬停 `×` 按钮（同 Magpie `.update-hide`），点击后在 `update-state.json` 记录 `dismissed_until = now + 72h`，3 天内不再弹出（除非发布更新的更高版本）。
- **下载超时策略**：Feed 请求设 `15s` 超时；安装包下载使用无总超时的 `fileClient` + **停滞检测（30 秒无新字节才中止）**，防止慢网速下载被固定超时误杀；支持可选 `mirror_prefix` 加速国内访问。

### 7.3 跨平台原子替换与重启（复刻 Magpie 核心）
1. **校验防篡改**：
   - 下载完成后先比对流式计算的 `SHA-256` 与 `latest.json` 中的 `sha256`，不一致立即删除暂存文件并报错；
   - macOS 额外执行 `codesign --verify`（若当前已安装版本带签名，则校验新包 Team ID 一致）。
2. **macOS（`.app` Bundle 原地原子互换）**：
   - 将下载的 `.zip` 解压至当前 `.app` 同级隐藏暂存目录（确保在同一 APFS/HFS+ 卷上）；
   - 调用 `unix.RenamexNp(stagedApp, currentApp, unix.RENAME_SWAP)` 单步原子互换新旧 `.app` 目录（永不出现应用消失瞬间），随后清理旧目录；
   - 拉起新进程（`open -n <currentApp>`）并退出旧进程。
3. **Windows（`.exe` Move-Aside + `MoveFileEx`）**：
   - Windows 锁定运行中 `.exe` 禁止直接覆盖，但允许重命名：先将运行中的 `kitchen-pass.exe` 移至 `kitchen-pass.exe.old`；
   - 调用 `windows.MoveFileEx(stagedExe, targetExe, MOVEFILE_REPLACE_EXISTING|MOVEFILE_WRITE_THROUGH)` 将新版本落盘；
   - 启动新 `kitchen-pass.exe` 并退出旧进程；新进程启动后自动静默清理 `*.old` 残留文件。
   - 若用户首次在 `Downloads` 目录双击绿色 `.exe`，可提示并自动复制到 `%LOCALAPPDATA%\Programs\kitchen-pass\kitchen-pass.exe`（无需管理员权限），保证开机自启与后续原地更新路径稳定。
4. **空闲安全重启（Graceful Drain）**：
   - 点击「重启以更新」时，先检查 `bridge` 是否有正在执行的飞书话题查证任务：
     - 若空闲：立即执行替换并重启；
     - 若忙碌：进入 `waiting` 状态，界面提示「等待当前 1 个协作任务完成后自动重启（也可点击立即重启）」，同时若用户在应用退出时存在 `ready` 暂存包，退出前自动完成替换，下次打开即新版本。

---

## 8. 桌面壳生命周期、托盘、单实例锁与开机自启

| 能力 | macOS 实现（对标 Magpie） | Windows 实现（对标 Magpie） |
|---|---|---|
| **窗口与标题栏** | `MacTitleBarHiddenInset` + `MoveToActiveSpace`（切虚拟桌面也能直接呼出）；全屏关闭时先 `UnFullscreen()` 再隐藏，防止黑屏 Space。 | 无边框现代标题栏（保留原生圆角、阴影与贴靠），右上角绘制原生风格最小化/最大化/关闭按钮。 |
| **关窗不退出** | 拦截 `WindowClosing` → `Hide()`，同时切换 ActivationPolicy 隐藏 Dock 图标，仅驻留菜单栏。 | 拦截 `WindowClosing` → `Hide()`，驻留右下角系统托盘。 |
| **系统托盘** | 左键呼出主窗口或快捷面板，右键菜单：`打开主界面`、`状态摘要`、`暂停/恢复监听`、`复制 MCP 地址`、`检查更新`、`退出`。 | 同左；图标随状态切换（在线 / 暂停 / 异常），Hover Tooltip 显示实时统计。 |
| **单实例锁** | 文件锁 + 本地 Unix Socket / Loopback 唤醒：二次启动向已有实例发送 `POST /api/app/show` 将主窗口置前并退出新进程。 | Named Mutex + Loopback 唤醒已有实例。 |
| **开机自启** | 自动生成/移除 `~/Library/LaunchAgents/com.kitchenpass.app.plist`。 | 自动写入/删除 `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`。 |

---

## 9. 工程目录结构与分阶段实施计划

```text
kitchen-pass/
├── main.go                    # 入口、单实例锁、版本注入 (-ldflags)、Wails v3 启动
├── go.mod
├── Makefile                   # build-darwin / build-windows / release-feed 脚本
├── docs/
│   ├── DESIGN.md              # 产品与体验设计文档
│   ├── UI-ANALYSIS.md         # Magpie UI 像素级规范
│   └── TECH-DESIGN.md         # 本文档（完整技术设计）
├── prototype/
│   └── index.html             # 已确认的交互原型（开发期对照基准）
├── internal/
│   ├── appdir/                # 跨平台配置目录与便携模式路径解析
│   ├── config/                # config.json / secrets.json 原子读写与脱敏导入导出
│   ├── store/                 # 纯 Go SQLite 初始化、迁移、4 张表 DAO
│   ├── feishu/                # WebSocket 长连接、OpenAPI 封装、云文档正文抽取
│   ├── runner/                # AgentRunner 接口 + T3CodeRunner（自动探测 + /mcp 客户端）
│   ├── bridge/                # 5 层硬过滤、按 thread_id 串行 Worker、轮次护栏与状态机
│   ├── mcpserver/             # 本地 Streamable HTTP MCP Server（4 个工具）
│   ├── update/                # Feed 检测、SHA-256 校验、darwin RENAME_SWAP / win MoveFileEx
│   ├── autostart/             # macOS LaunchAgent / Windows 注册表自启
│   ├── singleinstance/        # 单实例锁与已有实例窗口唤醒
│   └── gui/                   # Wails v3 托盘/窗口管理、HTTP /api/* + SSE、//go:embed assets
│       └── assets/            # 正式前端页面（基于 prototype/index.html 接入真实 API & SSE）
└── build/                     # macOS Info.plist、托盘模板图标、Windows .ico 与清单
```

### 分阶段实施里程碑
- **Milestone 1（基础底座与桌面壳）**：初始化 Go 模块与 Wails v3 壳层、单实例锁、托盘与关窗隐藏、配置/密钥分离存储、SQLite 4 张表、内嵌确认版 UI 并打通 `/api/overview` 与 SSE。
- **Milestone 2（核心双通闭环）**：落地 `internal/feishu`（长连接 + 测试连接拉群/拉成员 + 脱敏导出导入）、`internal/bridge`（5 层过滤 + 串行队列 + 轮次护栏）、`internal/runner`（`T3CodeRunner`）与 `internal/mcpserver`（4 个工具），完成 5 人飞书话题群端到端联调。
- **Milestone 3（自动更新与体验收口）**：落地 `internal/update`（Feed 检测、SHA-256 校验、macOS/Windows 原地原子替换、顶栏更新胶囊与空闲安全重启）、`internal/autostart` 与打包发布脚本。
