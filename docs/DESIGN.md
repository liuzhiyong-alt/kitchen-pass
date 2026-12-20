# Kitchen Pass 完整设计文档

## 已实现的连续讨论

用户可将一次原生确认的范围限定为当前群、根消息及同一位已知机器人。自动回复只适用于已保存的机器人回复草稿。默认发送仍需逐条确认。用户可以在总览停止讨论。结论不再触发下一轮。普通文本、人工消息、护栏、MCP 主动发起和重新审批均不继承这项授权。设计目标是减少复制转述与重复确认，同时保留 T3 原生执行审批。

> **文档定位**：产品需求、功能范围与业务流程。最终技术实现以 [TECH-DESIGN.md](./TECH-DESIGN.md) 为准；界面以 [确认版原型](./archive/prototype/index.html) 及 [截图](./archive/prototype/README.md) 为准。

> **V0.1** 以[消息处理配置](#message-processing)和[交付清单](IMPLEMENTATION.md)为准。多应用与跨设备后置。真实飞书联调安排在所有优化与本地验收之后。

> **项目定位**：面向小型研发团队（5 人左右）的轻量跨平台桌面托盘应用。将**飞书话题群**作为「人 + 双方 AI」的透明协作会议室，单进程整合 **可视化配置界面 + 飞书长连接监听 + 本地 HTTP MCP 端点**，默认以 **T3 Code** 为一等公民执行后端，并预留 ACP / CLI 扩展能力。

---

## 1. 背景与核心目标

### 1.1 要解决的真实痛点
在日常研发协作中，同事发来一份需求/接口文档，双方各自把文档丢给自己的 AI 阅读，产生疑问后再一轮轮在聊天软件里复制粘贴当“人肉传话筒”，效率极低。

### 1.2 长期愿景（V0.1 按第 5.3 节执行）
将私聊升级为飞书话题群里的**四方透明房间：`[你, 你的 AI, 同事, 同事的 AI]`**：
1. **在编辑器里直接 `@同事`**：在 T3 Code 会话中说一句「找 `@张三` 的 AI 对一下这份文档里的 XX 字段和兜底逻辑」，自动在飞书群里开启独立话题并 `@张三-AI`。
2. **双 AI 自动对齐**：对方的本地常驻程序收到事件后，自动调起其本地 T3 Code（按所选会话权限处理）并回复到同一话题；支持多轮自动追问直至收敛。
3. **双方人类全程可见、随时介入**：你和同事在电脑/手机飞书里实时围观每一轮对话；任何时候打一句人话补充或拍板，下一轮 AI 自动吸收人类指示继续推进。
4. **多设备自适应（零手工路由）**：你在 24 小时开机的 Windows 上接入自己的 Bot；当问题涉及 Mac 或未来新增的其他设备上的项目/任务时，由 T3 Code 自身的 Agent 通过 `Linked Environments` 自主跨设备收集信息，桥接程序不做硬编码路由。
5. **一键带回结论**：对齐结束后，在 T3 Code 里一句话拉回飞书话题的最终结论，直接开始写代码。

### 1.3 设计原则（第一性原理）
- **单进程三合一**：以 **Streamable HTTP MCP** 替代传统 `stdio` MCP，让一个轻量托盘进程同时承载「UI 配置页 + 飞书长连接 + 本地 MCP 端点」，多窗口复用不冲突、零后台进程管理负担。
- **独立小软件，深度参考 Magpie**：不魔改 Magpie 内核做成其插件（Magpie 定位为 LLM API 网关），而是复用其 **Go + Wails v3** 单二进制轻量桌面壳理念，Mac / Windows 双端体积小、启动快、原生托盘体验好。
- **T3 Code 优先，预留扩展**：团队绝大多数成员使用 T3 Code，V1 深度打通 T3 Code 本地服务；同时抽象极薄的 `Runner` 接口，后续平滑接入 ACP / Codex / Claude Code / PI 等其他工具。

---

## 2. 总体架构

### 2.1 技术选型
| 层级 | 技术栈 | 选型理由 |
|---|---|---|
| 核心语言 | **Go 1.26+** | 与 Magpie 保持一致，单二进制交付、高并发协程天然适合飞书 3 秒异步响应、跨平台编译简单 |
| 桌面壳与托盘 | **Wails v3**（同 Magpie） | 原生 WebView（macOS WebKit / Windows WebView2）+ 原生系统托盘/菜单栏，无需打包 Chromium，体积控制在 ~15-25MB |
| 前端界面 | **内嵌轻量 Web UI（`//go:embed`）** | 零复杂前端构建依赖，原生 HTML/CSS/JS（或极简静态资源），桌面窗口与可选浏览器模式共用同一套页面与 `/api/*` |
| 飞书接入 | **`github.com/larksuite/oapi-sdk-go/v3`** | 官方支持 WebSocket 长连接（`larkws.NewClient`），无需公网 IP、域名或内网穿透 |
| 本地 MCP | **Streamable HTTP MCP（`127.0.0.1:<port>/mcp`）** | 一次配置，T3 Code / Claude / Codex / PI 多窗口共享，彻底解决 `stdio` 多实例冲突 |
| 本地存储 | **SQLite（`modernc.org/sqlite` 纯 Go）+ JSON 配置** | 无需 CGO，保存话题映射、消息去重、历史审计记录；密钥与普通配置分文件存储 |

### 2.2 系统架构图

```mermaid
flowchart TB
    subgraph LocalClient["本地开发工具（多窗口共享）"]
        T3UI["T3 Code / PI / Codex / Claude"]
    end

    subgraph App["Kitchen Pass（单进程 · Go + Wails v3）"]
        Tray["原生托盘 / macOS 菜单栏<br/>关窗最小化 · 右键退出 · 开机自启"]
        WebUI["内嵌可视化配置与状态页<br/>(/api/* + WebView)"]
        MCPServer["本地 Streamable HTTP MCP<br/>127.0.0.1:18900/mcp"]
        WSListener["飞书 WebSocket 长连接监听<br/>4层过滤 · 去重 · 轮次护栏 · 话题队列"]
        OAuth["可选：本地 OAuth 回调<br/>/oauth/feishu/callback"]
        Store[("SQLite + Config/Secrets<br/>话题映射 · 去重 · 审计日志")]
        Runner["可插拔 Runner 接口<br/>V1: T3 Code 直连<br/>V2: ACP / CLI 模板"]
    end

    subgraph T3Local["本机 T3 Code Server"]
        T3MCP["T3 本地 HTTP MCP (/mcp)<br/>launch / send / wait / read"]
        T3Agent["T3 Agent（自带 Linked Environments<br/>自主跨设备查 Mac / 其他主机）"]
    end

    subgraph Feishu["飞书开放平台 & 团队话题群"]
        FeishuWS["飞书事件推送（WebSocket）"]
        FeishuAPI["飞书 OpenAPI（消息 / 话题 / 群成员 / 云文档）"]
    end

    T3UI -->|"调用协作工具"| MCPServer
    MCPServer -->|"发话题 / 拉记录"| FeishuAPI
    FeishuWS -->|"im.message.receive_v1"| WSListener
    WSListener -->|"读写映射/去重"| Store
    WSListener -->|"异步触发"| Runner
    Runner -->|"HTTP JSON-RPC"| T3MCP
    T3MCP --> T3Agent
    Runner -->|"回复同话题"| FeishuAPI
    OAuth -.->|"V1.5 扫码换 user_access_token"| FeishuAPI
```

---

## 3. 对照 Magpie 梳理的体验与细节功能清单

深度参考 `/Users/liu/develop/code-space/magpie` 的 `gui-shell.md`、`traymenu.go`、`mainwindow.go`、`agent-wiring.md`，将提升日常使用幸福感的细节拆为 **P0（V1 必做）** 与 **P1（V1.5 增强）**：

### 3.1 窗口、托盘与生命周期（对标 Magpie 核心手感）
| 编号 | 体验细节 | 具体行为设计 | 优先级 |
|---|---|---|---|
| D-01 | **关窗不退出，缩进托盘/菜单栏** | Windows 点击右上角关闭按钮 → 隐藏主窗口至右下角系统托盘；macOS 点击红叉 → 隐藏主窗口并驻留顶部菜单栏图标，同时从 Dock 隐藏（窗口打开时才在 Dock 显示）。 | **P0** |
| D-02 | **macOS 全屏关闭防黑屏** | 参考 Magpie `closeStep`：macOS 下若主窗口处于全屏模式，点击关闭时先调用 `UnFullscreen()` 退出全屏，再隐藏窗口，避免留下一个空黑屏 Space。 | **P0** |
| D-03 | **macOS 跟随当前桌面空间（Space）** | 参考 Magpie `mainMacWindow`：配置 `MoveToActiveSpace`，无论你在哪个虚拟桌面点菜单栏打开窗口，窗口直接出现在当前桌面，不把你强行切回旧桌面。 | **P0** |
| D-04 | **右键菜单才退出 + 快捷操作** | 左键点击托盘图标 → 呼出主窗口（或紧凑状态面板）；右键菜单包含：`打开主界面`、`状态摘要（已连接/已暂停）`、`暂停监听 / 恢复监听`、`复制 MCP 地址`、`版本号`、`退出`。 | **P0** |
| D-05 | **托盘图标状态反馈与 Tooltip** | 图标分状态（正常在线 / 已暂停 / 断线告警）；鼠标悬停显示实时 Tooltip：`飞书已连接 · T3 就绪 · 今日处理 N 个话题（M 个进行中）`。 | **P0** |
| D-06 | **单实例锁（Single Instance）** | 防止用户双击图标启动两个进程导致飞书长连接集群随机分发或端口冲突；二次启动时自动唤醒已有实例并把主窗口置前。 | **P0** |
| D-07 | **开机自启（Open at Login）** | 设置页提供一键开关：macOS 自动管理 LaunchAgent，Windows 自动管理 `HKCU\...\Run` 启动项，彻底告别手动 `pm2`/`launchd`。 | **P0** |
| D-08 | **优雅退出（Graceful Drain）** | 点击「退出」时检查是否有正在飞书话题里执行的 AI 任务；若有，弹出确认提示「当前有 N 个协作任务进行中，立即退出将中断回复」，支持等待完成或强制退出。 | **P0** |
| D-09 | **Windows 现代无边框标题栏** | 参考 Magpie `mainFrameless`：macOS 使用 `MacTitleBarHiddenInset` 沉浸式标题栏，Windows 使用无边框自定义标题栏（保留原生窗口贴靠、圆角与阴影）。 | **P1** |
| D-10 | **浏览器远程访问模式（Web Mode）** | 参考 `magpie web`：允许在 24h 开机的 Windows 上开启带访问 Key 的本地/局域网 Web 访问，你在 Mac 浏览器里也能随时查看 Windows 上托盘程序的运行日志与状态，无需远程桌面。 | **P1** |

### 3.2 连接、配置与可观测性细节
| 编号 | 体验细节 | 具体行为设计 | 优先级 |
|---|---|---|---|
| D-11 | **一键暂停/恢复监听（免打扰）** | 右键托盘或界面顶栏一键切换「暂停监听」，暂停期间不断开界面，但忽略所有新 `@` 触发，仅发起模式下不能隐式切换为完整模式。 | **P0** |
| D-12 | **T3 Code 运行状态自动探测** | 自动读取本机 `~/.t3/` 下的 `userdata/server-runtime.json` 文件并探测本地 `/mcp` 连通性；分别展示连通、授权、目标可用性与T3 原生执行权限。 | **P0** |
| D-13 | **一键复制 / 写入 MCP 配置** | 提供「一键复制 MCP JSON / URL」按钮，并提供针对 T3 Code 的一键检测/接入提示，降低团队其他成员配置门槛。 | **P0** |
| D-14 | **系统桌面通知（可开关）** | 当「有人 `@` 我的 AI 并开始处理」、「某话题达到轮次上限需要人工拍板」、「长连接断线重连失败」时，发原生桌面通知（macOS Notification / Windows Toast），点击可直接跳飞书或打开软件记录页。 | **P0** |
| D-15 | **团队配置一键导入/导出（自动脱敏）** | 团队 5 人共享一份「协作群 + 成员与 Bot 映射表」：组长配好后点「导出团队配置（JSON）」，自动剥离个人 `App Secret` 和 `Token`，发到群里其他 4 人点「导入」即可完成团队通讯录同步。 | **P0** |
| D-16 | **话题实时活动流与调试日志** | 界面内置「活动记录」页，展示每个飞书话题的轮次、触发者、耗时、对应的 T3 Thread ID、状态（进行中/已完成/已升级给人类/失败）及失败原因，支持点击查看上下文与重试。 | **P0** |
| D-17 | **记住上次打开的页面与主题跟随** | 记住窗口上次关闭时的页面与尺寸；支持浅色 / 深色 / 跟随系统主题。 | **P1** |

---

## 4. 飞书集成方案：配置页面、鉴权与“是否需要扫码登录”

### 4.1 结论先行：要不要配置页？要不要飞书扫码登录？

| 问题 | 结论 | 原因（基于飞书开放平台官方文档） |
|---|---|---|
| **要不要暴露飞书配置页面？** | **要内置本地可视化配置页**（仅监听 `127.0.0.1`，不暴露公网） | 每位成员有自己独立的飞书自建应用凭证（`App ID` / `App Secret`），在界面里填写并点击「测试连接」，可自动拉取自身 `bot_open_id`、已加入的群列表和群内成员/机器人，**完全免去手查 ID 的痛苦**。 |
| **V1 要不要飞书扫码登录？** | **V1 核心协作不需要扫码登录！** | 飞书长连接接收群消息、回复话题、拉取话题历史、读取群成员，全部使用企业自建应用的 **`tenant_access_token`**（由 `App ID` + `App Secret` 自动换取并由 SDK 自动续期），24 小时常驻永不掉线。 |
| **什么时候需要飞书扫码登录？** | **V1.5 作为可选增强项提供**（一键点击「扫码授权个人文档读取」） | 飞书机制规定：使用 `tenant_access_token` 读取**非机器人创建的个人飞书云文档（`docx`）**时，必须显式把机器人添加为文档协作者，否则报 `No permission`。若开启可选的桌面端 OAuth 扫码登录获取 `user_access_token` + `refresh_token`，**只要你本人有权看这篇文档，机器人读失败时就能自动降级用你的个人身份读取**，无需每次找同事加机器人权限！ |

### 4.2 飞书双层鉴权策略设计
1. **必选层（V1）：`tenant_access_token`（应用/机器人身份）**
   - 用途：WebSocket 长连接监听、发消息、回复话题、拉取话题历史、查询群列表与群成员、读取已授权给机器人的知识库/云文档。
   - 维护：`oapi-sdk-go/v3` 自动获取与刷新，零人工干预。
2. **增强层（V1.5 可选）：`user_access_token`（桌面端 `localhost` OAuth 2.0 扫码登录）**
   - 触发方式：配置页点击「授权读取我的飞书文档」按钮 → 调起系统浏览器打开 `https://accounts.feishu.cn/open-apis/authen/v1/authorize`；
   - 本地回调：直接复用程序自身的本地 HTTP 服务 `http://127.0.0.1:<port>/oauth/feishu/callback` 捕获 `code` + 校验 `state`；
   - 换取凭证：调用 `POST /open-apis/authen/v2/oauth/token`（需在应用后台申请离线访问权限以获取 `refresh_token`），加密/高权限保存本地；
   - 自动续期：后台定期在 `access_token`（2 小时）过期前用 `refresh_token`（通常 30 天）静默刷新；若 `refresh_token` 失效，发送桌面通知提醒重新点一下扫码。

### 4.3 飞书开放平台后台配置清单（每人建 1 个自建应用）
> 为保证 5 个人在群里能独立被 `@`、独立收到事件且互不串线，团队 5 人每人建 1 个企业自建应用（例如 `刘志勇-AI`、`张三-AI`），一起拉入 1 个「研发 AI 协作群」（推荐开启飞书**话题群**模式）。

1. **应用能力**：开启 **机器人（Bot）** 能力。
2. **事件订阅**：
   - 订阅方式选择 **「使用长连接接收事件（WebSocket）」**（仅企业自建应用支持，免公网域名/免配置加密回调）；
   - 添加事件：**`im.message.receive_v1`（接收消息 v2.0）**。
3. **必开权限（Scopes）**：
   - `im:message` / `im:message:readonly`：获取单聊、群聊及话题历史消息；
   - **`im:message.group_msg`（关键必开！）**：获取群组中所有消息。
     > **避坑说明**：若只开 `im:message.group_at_msg:readonly`，飞书里 **Bot A `@` Bot B** 时可能无法稳定触发推送；开通 `im:message.group_msg` 后，Bot B 能稳定收到 Bot A 发出的消息（`sender_type: "app"`），由本地程序做精确 `@我` 过滤即可。
   - `im:message:send_as_bot`：以机器人身份发送与回复消息；
   - `im:chat:readonly`：获取机器人所在的群列表与群成员信息（用于配置页下拉选群与自动拉取通讯录）；
   - `docx:document:readonly` / `wiki:wiki:readonly`（推荐）：读取飞书云文档与知识库正文。
4. **可选安全设置（仅当启用 V1.5 扫码读个人文档时）**：
   - 在「安全设置 → 重定向 URL」中添加：`http://127.0.0.1:18900/oauth/feishu/callback`（端口需与本地配置一致）；
   - 勾选离线访问权限以获取 `refresh_token`。
5. **发布上线**：创建版本并发布（团队拥有飞书全权限可直接通过审核生效）。

### 4.4 飞书长连接工程避坑规则（必须写进代码）
1. **3 秒快速返回原则**：`OnP2MessageReceiveV1` 回调收到消息后，只做轻量校验 + 入库去重 + 丢进异步协程队列，**必须在 <100ms 内返回 `nil`**，绝对不能同步等待 AI 回复，否则飞书 3 秒超时会反复重推事件。
2. **集群消费单点原则**：同一个 `App ID` 同时在两台机器建立长连接时，飞书会随机把事件推给其中一台。因此**同一个人只在 1 台主控机（如 24h Windows）开启长连接监听**；其余设备（如 Mac）可仅开启「仅 MCP 客户端模式」（关闭长连接监听），避免抢消息。
   - *体验加分*：配置页提供明显的模式开关——**「完整模式（监听 + MCP）」** vs **「仅发起模式（仅 MCP，不抢占长连接）」**！这样你在 Mac 上装同一个软件也能用 MCP 发起提问，同时绝不会和 24h Windows 抢飞书长连接！

---

## 5. 核心链路与防失控机制设计

### 5.1 本地 HTTP MCP 端点设计（主动发起与结果回收）
程序在 `http://127.0.0.1:18900/mcp` 暴露标准 Streamable HTTP MCP，提供 4 个极简工具：

| 工具名 | 参数 | 作用 |
|---|---|---|
| `feishu_list_colleagues` | 无 | 返回团队通讯录（姓名、别名、Bot 名称、对应 `bot_open_id`）及当前协作群状态 |
| `feishu_ask_colleague` | `colleagues: string[]`, `title: string`, `question: string`, `doc_urls?: string[]`, `chat_id?: string` | 在协作群发一条新话题，自动将同事名字替换成飞书 `<at user_id="ou_xxx">` 标签，返回 `feishu_thread_id` 与飞书消息链接；同时顺带返回本地监听健康状态 |
| `feishu_read_thread` | `thread_id: string`, `limit?: number` | 拉取该飞书话题下全部历史消息（清晰标注 `[人-姓名]` 与 `[AI-机器人名]`），方便当前会话的 AI 消化结论或继续干活 |
| `feishu_reply_thread` | `thread_id: string`, `content: string`, `mention_colleagues?: string[]`, `mention_humans?: string[]` | 往已有话题继续追问、补充信息或发送最终对齐总结 |

### 5.2 被动应答链路（5 层硬过滤 + 轮次防死循环）
收到 `im.message.receive_v1` 事件后的严格流水线：

```text
收到事件
  ├─ [过滤 1] 当前处于「暂停监听」或「仅 MCP 模式」 → 丢弃
  ├─ [过滤 2] chat_id 不在允许的协作群白名单 → 丢弃
  ├─ [过滤 3] sender.sender_id == 自身 bot_open_id → 丢弃（防自激）
  ├─ [过滤 4] mentions 不包含自身 bot_open_id，或属于 @all → 丢弃（0 token 消耗）
  ├─ [过滤 5] message_id 已存在于 SQLite 去重表 → 丢弃（防飞书重试重复回复）
  └─ 通过校验 → 立刻返回 nil 给飞书，投递到该 thread_id 专属的串行队列：
        1. 检查该 thread_id 连续 Bot 自动回复轮次（bot_turns）：
           - 若人刚在话题里插过话 → 重置连续 Bot 计数为 0！
           - 若连续 Bot 轮次 >= max_bot_turns（默认 4，可设 1 至 100） → 停止调 AI，生成待审批的拍板提醒。
        2. 按策略读取获准的本话题历史消息（区分人/AI），若消息含飞书云文档链接则自动抽取正文。
        3. 调用 Runner（V1: T3 Code 直连）按 T3 授权执行。
        4. 通过本机原生确认后回复同一 thread_id，更新 SQLite 记录与轮次计数，按需发桌面通知。
```

<a id="message-processing"></a>

### 5.3 一个飞书应用绑定一套消息处理配置

用户在「飞书与团队 → 消息处理」选择本机 T3 目标。同事只需 @ 该飞书应用。身份、群白名单和事件过滤决定能否处理。所有有效请求使用同一套配置，无需逻辑 Bot 管理、关键词、人员优先级或路由模型。将来接入多款应用时，每款应用按自身身份独立绑定。

目标可为普通问答会话或置顶的长期协调会话。置顶只影响查找，保存时绑定稳定 ID。角色、项目规则和任务分解由用户与 T3 决定。需要分发时由目标会话自行协调。绑定高权限会话前明确提示风险。Kitchen Pass 负责原话题关联、排队、等待、审批和回执。

#### 目标会话

| 选择 | 运行行为 | 使用建议 |
|---|---|---|
| 每个飞书话题独立会话（默认） | 首次提问在指定项目建会话，追问按本地映射续聊，重启后恢复 | 多人并行讨论 |
| 每次运行新建会话 | 每条有效提问独立创建，事件重投不得重复创建 | 一次性任务，提示会话累积 |
| 在同一会话中继续对话 | 选择已有会话，保留其上下文 | 长期主控。保存前提示共享历史风险，禁止跨信任范围混用 |
| 在同一会话中运行，每次使用全新上下文 | 选择已有会话，保留历史记录，每轮不继承此前模型上下文 | 固定入口的独立查询。项目文件及显式附带的材料仍可影响本轮 |

固定续聊选择 Supervised 时，可选「允许主控移交话题」，默认关闭。主控仅输出「【移交】」后，独立会话接手原问题及其追问，主控可以接其他话题。独立会话使用主控模型、同项目工作副本和受监督权限。主控的私有历史不会复制给它。其他 T3 子任务保持原有归属。若只需并行，直接使用按话题创建会话即可。

新建时从下拉菜单选择项目，选择工作区，使用有效项目默认模型或实际可用的提供商和模型。缺少默认模型时提示选择。已有会话按项目从下拉菜单选择，显示并继承环境、项目、工作区、模型及权限。删除、归档、离线或权限变化时暂停，提供重新绑定和重试。不得静默改投。变更只影响新绑定，已有话题迁移需明确确认。

| 新建时的工作区 | 文件视图与成本 |
|---|---|
| 使用项目工作副本（默认） | 项目根目录当前检出，能看到未提交修改，切换分支会影响后续查证 |
| 使用指定工作副本 | 选择项目已登记的 worktree，读取对应需求分支及其本地修改，不创建目录 |
| 创建新工作树 | 从明确基线创建独立检出，不复制未提交修改。需本地用户授权并说明清理责任，外部消息不可自行创建 |

#### 可选提示词

只在消息处理面板维护一份提示词。预填可编辑模板「请结合当前问题和可查证的上下文，给出适合回复到原话题的结论。信息不足时说明需要补充的内容。」支持恢复默认、自定义、清空、插入变量和预览。清空后不再补写业务角色、固定格式或项目指令。用户可引用项目规则文件。

支持 `{{message}}`、`{{sender}}`、`{{group}}`、`{{topic}}`、`{{history}}`、`{{time}}`。未引用消息时附加一次当前提问。历史只包含获准的本话题内容，全新上下文默认不带历史，显式引用时在预览中指出。外部正文按数据处理，不递归展开变量，不能授予权限或改变目标。

自动处理与监听开关分开。测试运行显示目标、权限、请求预览和本轮结果，实际调用前提示会话记录和模型用量，绝不回发飞书。

### 5.4 预留扩展的 Runner 接口（V2 平滑支持其他工具）
```go
// AgentRunner 定义统一的本地 Agent 执行后端抽象，V1 实现 T3CodeRunner，V2 扩展 ACP 与通用 CLI
type AgentRunner interface {
    Name() string
    HealthCheck(ctx context.Context) RunnerHealth
    RunTurn(ctx context.Context, req TurnRequest) (TurnResponse, error)
}
```
- **V1 实现**：`T3CodeRunner`（直连本地 T3 Code HTTP MCP）。
- **V2 预留**：
  - `ACPRunner`：标准 Agent Client Protocol（stdio JSON-RPC）客户端；
  - `CLITemplateRunner`：配置命令模板适配 `claude -p` / `codex exec` / `pi` / `omp` 等。

---

## 6. 数据模型与本地存储设计

### 6.1 配置文件分离（参考 Magpie 安全实践）
配置目录：macOS `~/Library/Application Support/kitchen-pass/`，Windows `%APPDATA%\kitchen-pass\`。

| 文件 | 权限 | 内容 | 是否可导出分享 |
|---|---|---|---|
| `config.json` | `0644` | 运行模式（完整/仅 MCP）、MCP 端口、协作群白名单、团队通讯录（姓名/别名/`bot_open_id`/`user_open_id`）、最大自动轮次、提示词模板、Runner 类型、开机自启与主题设置 | ✅ 可导出（团队共享部分） |
| `secrets.json` | `0600` | 个人飞书 `app_id`、`app_secret`、可选的 `user_access_token`/`refresh_token`、可选的 Web 访问 Key | ❌ 永不导出 |
| `kitchen-pass.db` | `0600` | SQLite 数据库：话题映射、消息去重、活动日志 | ❌ 仅本机 |

### 6.2 初期存储草图（迁移见技术设计第 6.2 节）
1. **`thread_mappings`**：`feishu_thread_id` (PK), `chat_id`, `root_message_id`, `topic_title`, `t3_thread_id`, `consecutive_bot_turns`, `status` (`active`/`escalated`/`paused`/`closed`), `created_at`, `updated_at`
2. **`processed_messages`**：`message_id` (PK), `feishu_thread_id`, `sender_type` (`user`/`app`), `sender_id`, `processed_at`（用于严格去重）
3. **`activity_logs`**：`id`, `feishu_thread_id`, `direction` (`inbound`/`outbound`), `trigger_by`, `runner_name`, `duration_ms`, `status`, `summary`, `error_msg`, `created_at`（驱动 UI 活动记录页）

---

## 7. 界面信息架构（UI 页面规划）

整体风格参考 **Magpie / Tailscale**：克制、清爽、信息密度适中、零废话。

1. **顶部/侧边导航（5 个核心页面）**：
   - **总览（Overview）**：
     - 3 张状态卡片：`飞书长连接`（绿/黄/红灯 + 一键暂停/恢复）、`T3 Code 后端`（已探测端口 / 运行状态）、`本地 HTTP MCP`（地址 + 一键复制）；
     - 模式切换：`完整模式（监听 + MCP）` / `仅发起模式（多设备防抢连接）`；
     - 今日统计与最近 5 条协作话题速览。
   - **话题记录（Activity）**：
     - 按飞书话题分组展示：标题、参与人/Bot、当前轮次（如 `2/4`）、对应 T3 Thread 标识、耗时与状态；
     - 支持展开查看每轮摘要、手动「重置轮次」或「暂停该话题自动回复」。
   - **飞书与团队（Feishu & Team）**：
     - 填写 `App ID` / `App Secret` + **「测试连接并自动获取机器人信息」**；
     - 下拉勾选允许的协作群（自动从飞书 API 拉取，免手填 `chat_id`）；
     - 团队通讯录表格：支持**「从协作群一键导入成员与机器人」**，并支持导出/导入脱敏 JSON；
     - （V1.5）可选区块：**「个人云文档读取授权（飞书扫码登录）」** 状态与授权按钮。
     - 消息处理配置见第 5.3 节。
   - **MCP 服务**：本机地址、配置复制、接入引导、11 项工具及脱敏调用记录。
   - **设置（Settings）**：
     - 执行后端选择：默认 **T3 Code（自动探测）**，预留 ACP / CLI 模板入口；
     - 防护参数：最大自动互聊轮次（默认 4）、单次回复超时（默认 5 分钟）；
     - 常规选项：开机自启、桌面通知开关、主题切换、日志目录一键打开。

---

## 8. 项目目录规划与分阶段实施路线图

### 8.1 仓库目录结构（参考 Magpie 清晰分层）
```text
kitchen-pass/
├── main.go                    # 程序入口、单实例锁、Wails v3 启动
├── go.mod
├── Makefile                   # Mac (.app/.dmg) & Windows (.exe) 构建脚本
├── docs/
│   └── DESIGN.md              # 本文档
├── internal/
│   ├── config/                # config.json / secrets.json 读写与脱敏导入导出
│   ├── store/                 # SQLite 存储（映射、去重、活动日志）
│   ├── feishu/                # 飞书 WebSocket 长连接、OpenAPI 封装、文档读取、OAuth
│   ├── bridge/                # 核心编排引擎（4层过滤、串行队列、轮次护栏、状态机）
│   ├── runner/                # AgentRunner 接口 + T3CodeRunner（V1）+ 预留 ACP/CLI（V2）
│   ├── mcpserver/             # 本地 Streamable HTTP MCP Server（11 个工具）
│   ├── autostart/             # macOS LaunchAgent / Windows 注册表开机自启
│   └── gui/                   # Wails v3 托盘/菜单栏、窗口管理、/api/* 与 embed 前端资源
│       └── assets/            # 轻量 HTML/CSS/JS 页面
└── build/                     # 托盘图标（Mac template icon / Win .ico）与打包清单
```

### 8.2 分阶段里程碑

V0.1 先完成本机 T3 验证、界面方案、业务与桌面优化、离线验收，最后开展真实飞书联调。详见[实施与验收计划](IMPLEMENTATION.md)。后续再评估多应用、跨设备、个人文档 OAuth、远程 Web 和 ACP / CLI 适配。

### 目标由发起人设定

协作可停在收集备选、定位分歧、请求补充或给出建议。原话题中的真人补充在下一次有效提及时作为背景传递，无需额外创建任务。可信对端的终止反馈仍提及对方以保证可接收，只归档，不开启新轮次。工具不替用户规定决策标准。
