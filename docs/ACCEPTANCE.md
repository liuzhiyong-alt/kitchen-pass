# 开发验收记录

## 2026-12-20 前端目录与下拉选择

[回归输出节选](evidence/layout-20261220.txt)覆盖前端迁移（515cdb4）及安装说明（3885a69）。构建日志及六份工作树快照校验表另存于本机私有备份 kitchen-pass-20261220-3Tuasq，未随仓库分发。

- 项目与会话统一使用单个原生下拉框。新增用例先在旧行为下检出两个搜索框，再验证四种策略、大量候选、会话切换和模型、工作区继承。协作群及话题搜索保留。
- Go 竞态与 headless 各 15 个包通过，静态检查通过。Node 共 48 项通过、0 跳过。离线冒烟验证 MCP 工具和拒绝外发。
- 独立源码快照按 README 以本地版本号 0.0.0 构建 macOS arm64 和 Windows amd64。Mac 通过签名验证，有 SDK 部署版本链接警告。Windows PE 资源校验通过。没有创建发布版本。
- Mac 更新后回读 8 个嵌入资源，内容与源码一致，配置校验不变。Windows 同源原生冒烟通过，安装实例回读新路径下的处理脚本和样式，与源码一致。未外发飞书消息。

## 2026-12-20 目录、群成员导入与话题移交

[脱敏记录](evidence/routing-20261220.txt) 区分真实隔离 T3、协议测试和本机只读检查。无真实飞书外发。

- 隔离 T3 跑通四策略六轮。新增并行测试在同一次 SQLite 查询中发现两个不同会话、不同轮次同时等待回收，分别检查最终草稿。按话题、每次新建均通过，不据此推断模型服务内部调度。
- 首次移交测试复现执行模型复述主控信号，单纯强调角色仍不稳定。将共用模板和原始问题分开后，原测试连续两次通过。每次主控分派两个话题，重开数据库后各追问一次，核对两个不同代号和会话归属。协议测试另行阻塞 A，要求 B 在释放 A 前生成正确草稿。
- 开关默认关闭，只允许受监督的固定续聊。独立执行会话再次返回移交信号会报错。任意 T3 子任务不自动接管飞书话题。带未结束子任务的进度不会当作最终文本。桌面本机测试仅试跑配置目标。
- 整群及指定人导入在隔离配置和测试名单验证，覆盖 52 人、机器人分列、去重、确认与名单变化。Mac 真实禁用群拒绝预览。暂停监听后临时启用指定群，整群预览 11 人，新增 10 人、跳过 1 人，另列 3 个机器人。按姓名精确查询后用用户 ID 预览，选中 1 名已有成员，新增 0 人。未写入通讯录，原开关已恢复。浏览器验证外链调用、六项变量悬停及焦点、模型超时保留选择和项目失效后的重新选择。
- Mac 已备份程序及数据库并更新，配置校验一致，连续两次读取 30 个项目、所选项目 7 个会话、33 个模型。原生界面实际切换独立话题、项目和模型，未保存测试草稿。系统浏览器打开请求成功，未核对最终网页加载。自动处理关闭。未在真实群复演移交。
- 复核修正后 15 包竞态、静态检查和 47 项浏览器、离线与构建测试通过。补测改权清除移交、拒绝递归与错误配置、原文恢复、提示词变化、提交未知和父级目录超时。恢复时已确认的固定轮次优先取得会话。
- 原先新会话首轮带图会报错。用隔离 T3 确认启动请求支持附件后，实测首轮识别蓝色 PNG，并在另一组主控分派与追问测试后将绿色 PNG 经主控移交，执行会话正确识别。图片来源为本地测试色块，未重测飞书下载。固定会话全新上下文仍不接受图片。
- Windows 首次安装 27 个文件增量，原版重编译和运行版本哈希一致。同源测试构建原生冒烟通过，安装版本验证单例、31 个项目、30 个模型、两种配置工具字段和凭证配置不变。
- Windows 最后 8 个文件增量已原位安装，单例和同源原生冒烟复测通过，31 个项目、30 个模型，配置、凭证及便携标记未变化。Mac 全仓 headless 通过，路由、移交恢复和成员导入等核心用例随机顺序竞态复跑 10 次通过。

## 2026-12-20 桌面与本机 Agent 回归

- `go test -race -count=1 ./...` 有 15 个包通过，`go vet ./...` 通过。浏览器、离线程序及构建测试 44 项通过，无跳过。另跑 `node scripts/smoke.mjs <程序路径>` 核对 11 个准确工具名、无副作用预览、无原生确认时整批拒绝、外发拒绝、端口切换及正常退出。
- macOS 开发版签名校验通过。升级前备份程序与 SQLite，升级后 T3 与飞书已连接。4 条原等待话题中，3 条末尾有机器人反馈或结论及飞书消息 ID，迁移为已完成。普通回复仍为等待，处理中及待发送均为 0。在 Mac 原生窗口依次点击「已完成」「等待回复」「处理中」「全部话题」，依次显示 3、1、0、4 条。护栏选中原有 6 轮，更新来源默认折叠。测试覆盖迁移重跑、人工重开、暂停期间收到反馈、发送失败及草稿重审后有新消息的情况。
- 使用真实 MCP 列出 11 项工具，读取状态、项目目录和话题。批量预览关闭监听和设置 9 轮未落盘，101 轮被拒绝。经两次独立的 macOS 原生确认将 6 轮改为 7 轮再恢复为 6 轮，配置文件 SHA-256 与升级前一致。未开启测试群、自动处理或信任，未发送群消息。
- 真实通讯录中无别名的成员原本返回 null，原样预览触发 -32602。改为返回空数组后，原样回填两名成员得到 changed=false。将现有 T3 目标、群、成员、提示词和轮次合并预览，返回 changed=true、applied=false，回读配置未变。
- 只开监听时，原生 T3 关闭自动处理仍能记录有效结束反馈，测试验证执行次数为零。批量新增按协议上限测试 50 名成员，确认一次且所有编号唯一。Mac 再次实测 6 → 7 → 6 后拒绝 8 轮请求，仍为 6 轮。[脱敏回归输出](evidence/desktop-agent-20261220.txt) 包含签名、图标、备份、MCP 及测试结果。
- Windows 增量版首次核验时 T3 就绪，MCP 发现 11 个工具，预览 7 轮后保留 4 轮，两个无别名成员回填未触发变更。升级后处理中 0、等待回复 1、已完成 2。原生离线脚本最初把回执面板留存当作失败。现按原审批编号检查拒绝回执，并核对待办清空、无重试入口。最终版 Windows WebView2 离线原生脚本通过，退出码 0。备份后原位更新，单实例、图标、T3、话题数和 MCP 回读正常，配置、凭证和提示词哈希不变。监听、群、自动处理和信任保持关闭。
- 话题详情改用复制标题，移除无法稳定定位飞书客户端的按钮。高级更新来源折叠显示，保留旧配置。出餐铃图标已检查 macOS 应用资源和 Windows PE 资源。未验证操作系统实时切换主题及正式在线安装。

<a id="materials"></a>

## 2026-12-20 双机资料协作与真人参与

同一版程序在 macOS 和 Windows 便携实例运行。各用自己的机器人和受监督的 T3 专用会话，分别通过原生窗口仅信任测试群内对端。演练材料专门创建，未使用业务数据或预填答案。

- 飞书原话题回查 10 条，含主题和两个云链接、4 个附件、两条真人直接回复、机器人提问、追问及反馈。首条真人回复在配置前发出，第二条在双方监听时发出，均未提及机器人。没有额外启动任务，下次有效提及时两端纳入上下文。未验证所有群成员的事件推送。
- Windows 读取新版云文档核验词、在线容量表、XLSX 报价、MD 无障碍说明、TXT 时间及 PNG 色块。真人补充 42 人、850 元和无障碍要求。Windows 指出南厅缺 6 个名额、北厅超预算 40 元。Mac 回读后确认，保留两项，列出未核实条件。Windows 自动记录终止反馈，未再启动任务。首条提问由飞书 CLI 以测试机器人身份发到已有话题，后续处理由两端 Kitchen Pass 完成。
- 第二个话题经 Kitchen Pass MCP 发起，本机确认一次。对端自动返回两个预约需求澄清问题。调用方收到 received、反馈正文和平台消息编号，原话题回查恰好两条。没有重复发送或强行作决策。
- Mac 另用真实 T3 验证 PNG、JPEG、GIF、WebP 色块识别。CSV、知识库链接和其他图片格式的双端群内传输未逐项实测。普通网页未自动抓取，旧版 XLS 不支持。
- 收尾撤销两端测试信任，停用测试群及自动处理，恢复原提示词。Windows 关闭监听。未发布正式版本。
- 之后仅修正自动处理、停止讨论和反馈提示文案及注释。最终代码通过 14 个 Go 包竞态测试、go vet、42 项浏览器及构建测试、Mac 构建和 Windows amd64 交叉编译。正式安装升级、长时间运行、物理断电恢复仍待验收。

<a id="discussion"></a>

## 2026-12-20 新版双机连续讨论

两端使用同一份生产代码，分别在 Mac 和 Windows 运行。群内新增一个真实话题，讨论待审批为零时能否安全重试。两端使用各自的固定 T3 会话和 Supervised 权限。测试提示词提供不同的真实源码片段与上轮回查统计，指定讨论分工和轮次，没有预填模型答案。双方均不使用工具，不进行业务修改。

| 顺序 | 设备 | 原话题实收内容摘要 | 授权 |
|---|---|---|---|
| 1 | Mac | 提出待审批为零时能否重发 | MCP 单次原生确认 |
| 2 | Windows | 指出应先回查，并问重启后能否恢复草稿和发送状态 | 首次原生确认连续讨论 |
| 3 | Mac | 给出排队恢复证据和执行编号未落库的风险，追问发送超时 | 首次原生确认连续讨论 |
| 4 | Windows | 区分执行去重和发送去重，要求给出处理建议 | 自动 |
| 5 | Mac | 已查实送达，无需重发。未知时先查飞书话题与执行记录 | 自动 |

两端 MCP 各回查到同样 5 条消息，平台消息 ID 均不同，未发生循环或重发。Windows 两条发送状态均为 sent。Mac 本地 5 条，Windows 本地 4 条，末条未提及 Windows，需主动回查。Mac 发送结论后自动撤权，Windows 残余授权已手动停止。两端原提示词已恢复，测试群和自动处理已禁用，Windows 监听已关闭。

同版本测试后发现普通群首次回复前单条消息接口仅返回应用 ID，已补齐本机身份展示。新增已领取但未确认执行编号时的重启提示。最终回归通过 14 个包的无缓存 Go 竞态测试、go vet、macOS 和 Windows amd64 构建、41 项浏览器及构建测试，0 跳过。收件重开、领取失败回滚、重复恢复、暂停取消、授权过期或撤销均有自动化覆盖。没有执行物理断电测试，最后两处修正未再发群消息。

<a id="dual-host"></a>

## 2026-12-20 双机与只读排障验收

- Windows x64 临时便携实例在未安装飞书客户端和 CLI 的环境中完成构建、启动、T3 Supervised 配对、独立应用鉴权、读取群成员和长连接收件。使用独立工作目录，未改 Windows 原仓库。Windows 构建早于本轮普通群根消息读取修复。
- Mac 通过 MCP 在已有真实话题提及 Windows 机器人。Windows 收到消息并在专用 T3 会话生成正确草稿，原审批过期，未自动发送。草稿生成、重新申请确认、飞书实际送达分别核验。
- 两端回查均确认尚未送达后，Windows 通过 MCP 重新申请同文回复，经原生窗口确认发出 KP-WIN-OK，再经原生确认反向提及 Mac。Mac 自动执行并取回 KP-MAC-OK，经原生确认回复。两端回查同一话题均为 8 条消息，含之前的 4 条记录，两条新回复各一次。Windows 原草稿直接审批送达仍待单独验证。
- Windows 本机测试入口使用临时构建对应的审批源码和真实回查统计，连续三轮核对重审条件、是否需要重试、仅凭待审批数能否判断送达。最后一轮未重复提供统计，仍准确复述两端各一次。关闭群后 MCP 拒绝读取，符合白名单约束。
- 两端已关闭测试群与自动处理，Windows 临时实例另关闭监听，保留配置与凭证。Mac 更新开发包重启后单实例运行，飞书和 T3 均重新连接，待审批和执行中均为零。
- 增加重审期限和送达未知提示后，14 个 Go 包通过无缓存竞态测试，go vet、macOS 构建和 Windows amd64 交叉构建通过，浏览器与构建测试 40 项通过、0 跳过。Windows 临时实例未部署这次界面更新。
- Mac 通过本机消息处理测试入口，在同一真实 T3 会话连续提问三轮。先查源码中并发去重，再追问重启续取和发送超时，最后要求给出同事未看到回复时的操作建议。结果与源码核对一致。此项没有向群内发送项目源码，也不计为飞书三轮收发。
- 并发同一消息只执行一次。已持久化运行编号且授权、时限仍有效时续取原轮。发送结果未知时先回查原话题。新发一条 @ 会产生新消息 ID，可能重复执行。已知缺口为去重登记后、内存队列中的任务持久化前进程异常终止，原事件重投会被过滤。该窗口由代码核对发现，未做实机断电测试。

<a id="local-integration"></a>

## 2026-12-20 常用实例联调

- 本机 18900 使用独立应用凭证，文件权限 0600。飞书租户鉴权、身份、群列表、WebSocket 就绪通过。已发布版本含 `im.message.receive_v1`。最初应用读取成员返回 99991672，补齐应用身份权限并发布后，Kitchen Pass 直接读到 11 位用户、3 个机器人，包含当前应用。旧机器人路径返回 404，已按实际响应改用 `GET /open-apis/im/v1/chats/{chat_id}/members/bots` 和 `data.items[].bot_id`。
- T3 常用实例 3773 通过 OAuth 配对，Supervised，项目工作副本、固定续聊、继承模型。Kitchen Pass 本机测试两次获得不同 run ID，第二次准确复述第一轮随机串。重启后授权和飞书连接恢复。清除本地凭证、保留草稿、禁用自动处理及忙时拒绝用临时配置验证，未撤销真实授权。
- 真实群测试仅允许指定群和本人。CLI 用户令牌缺少个人发送权限，使用已登录的飞书桌面端发送。首轮 @ 提问经过 WebSocket、发送者校验、指定 T3 会话、草稿、原生确认，飞书原话题显示 KP-OK。首问没有独立话题 ID，回复后才有。先写回归复现拆分，再修复为沿用根消息键。重启后追问仍为同一话题、同一会话的下一轮，草稿为 KP-OK。第二轮经本机确认后，飞书按两条消息 ID 回查，两条发送者均为应用、正文均为 KP-OK，根消息及话题 ID 一致。共 1 个本机话题、4 条问答记录。测试结束已关闭协作群与自动处理。新入站提及显示名称，旧标题保留原始占位符，不重写历史。
- 修复后重新执行 Go race（禁用测试缓存，14 包）、vet、macOS 构建、Windows amd64 交叉构建和浏览器及构建测试（39 项，0 跳过），均通过。Windows 桌面操作、跨 Space、通知、正式升级及团队验收仍未完成。

<a id="native-a"></a>

## A 配色与 T3 原生接入

| 验收对象 | 本轮证据及边界 |
|---|---|
| 正式程序 | macOS 编译的 Go 程序以独立数据目录运行，Chromium 打开真实本机页面。[浅色配置](evidence/native-a/message.png) · [紧凑深色配置](evidence/native-a/dark.png)。截图中属于临时项目，不涉及日常会话。 |
| 本机授权 | T3 Code Beta 0.1.16 独立实例，临时空仓库。界面发起 OAuth 注册、PKCE、本机回调，选择 Supervised，刷新后读到项目、模型和会话。测试运行取得 KP_UI，留空模板保存回读成功。测试结束后撤销两份临时授权，重新请求目录返回 HTTP 401。 |
| T3 原生调用 | `TestIsolatedT3` 验证启动、同请求重放、全新上下文及按轮回显。模型为 codex / gpt-6-luna。仅列出 T3 公布的模型，项目尚无会话时无法通过当前工作树工具列出已登记工作副本。 |
| 话题桥接 | `TestIsolatedBridge` 注入本地测试事件，真实调用 T3，逐轮重开 SQLite，核对四种策略、重复事件、线程和运行编号。未提供发送器，结果均为本地未发送草稿。 |
| 审批与恢复 | 2026-12-20，T3 0.1.16 Supervised 在临时仓库触发命令审批，待批期间实测会返回 running。确认后 `TestIsolatedResume` 取得 KP_APPROVED。另一次 `TestIsolatedApprovalRestart` 关闭桥接与 SQLite 后重新打开，恢复同一运行，确认后仅一份「未发送」KP_RESUMED。没有重启整机。 |
| 共享会话与网络 | `TestIsolatedSharedQueue` 将 A、B、A 送入同一固定会话，逐条核对归属。再次通过本地代理人为让首次 wait 返回 503，其余调用直通真实 T3。观测到 3 次 send、3 个正确回显。契约回归另覆盖 503 后 403 停止、撤权、暂停、收敛、换绑、超时和外发审批前持久化。 |
| 工作区 | `TestIsolatedWorktrees` 在临时仓库验证项目工作副本、新工作树和再次选用该工作树。macOS 的 /tmp 与 /private/tmp 按真实目录身份比较。 |
| 接入与外发 | 本地回归覆盖团队配对与过期导入、审批截止、回执、过期草稿重新审核及未知结果禁止重发。外发测试使用替身。过期重审限本进程最近 8 条、5 分钟内未尝试发送且上下文未变化的普通草稿，重启保留正文，不自动发出。 |
| 桌面与更新 | macOS 26.3 离线 Wails 窗口实测普通和全屏关窗、全屏切换时关窗、唤醒聚焦、二次启动唤醒和三轮位置尺寸记忆。临时签名应用包验证替换与重启失败回滚，测试下载校验失败重试及候选变更重新确认。没有覆盖用户安装。 |
| 回归 | 14 个 Go 包 race 通过，vet 通过，Node 浏览器与构建 39 项通过、0 跳过。macOS 构建和 Windows amd64 交叉构建通过。隔离用例单独运行，常规测试不会请求外部平台。 |
| 飞书早期联调（已更新，见上） | 本机 Kitchen Pass 凭证调用 SDK 和官方租户令牌接口均返回业务码 10003，未取得令牌。未保存机器人身份，已启用群为 0。未监听、未发送、未写用户配置。需有效应用凭证、指定测试群及收发授权，才能继续核对群成员、单应用收发、双端和五人试用。 |
| 仍需实机 | Windows 托盘、跨独立 Space 唤醒、系统通知实际投递、正式安装升级尚无证据。高权限会话未实跑。 |

只读复查飞书可运行 `KP_TEST_FEISHU_READONLY_DIR="$HOME/Library/Application Support/kitchen-pass" mise exec -- go test ./internal/feishu -run TestLiveTeamReadOnly -count=1 -v`。默认检查所选目录的应用及已启用群。可设置 `KP_TEST_FEISHU_READONLY_CHAT` 仅检查指定的已发现群，无需启用群，不输出凭证和成员身份。核验群为 0 时不能认定成员权限通过。

复跑本地回归时设置 `KITCHEN_PASS_OFFLINE_BINARY` 为新构建的程序绝对路径，`CHROMIUM_PATH` 为浏览器路径。执行 `mise exec -- go test -race ./...`、`mise exec -- go vet ./...` 和 `node --test frontend/tests/*.mjs build/*.test.mjs`。隔离测试另需在临时进程设置 KP_TEST_T3_ORIGIN、KP_TEST_T3_TOKEN、KP_TEST_T3_PROJECT、KP_TEST_T3_PROVIDER 和 KP_TEST_T3_MODEL，运行 `go test ./internal/app ./internal/runner -run TestIsolated -count=1 -v`。工作树另设 KP_TEST_WORKTREE=1，共享会话设 KP_TEST_QUEUE_THREAD，审批重开设 KP_TEST_APPROVAL=1，已有待批轮次设 KP_TEST_T3_THREAD 和 KP_TEST_T3_RUN。审批用例需在 T3 人工核对临时仓库的测试命令。仅可指向专用测试实例，运行会消耗模型用量，勿记录令牌。

> 历史基线。下文强制只读限制属于旧版，当前方案以[原生授权决策](T3-PERMISSIONS.md)和[交付计划](IMPLEMENTATION.md)为准。

## V0.1 前置验证

[本机 T3 0.1.16 验证记录](T3-VERIFICATION.md) · [脱敏结果](archive/evidence/t3-0.1.16.txt) · [后续验收清单](IMPLEMENTATION.md)。隔离实例已验证会话和工作区能力，未验证 Kitchen Pass 自动执行。下文保留此前各平台的历史结果与限制。

## 历史实现

基准：`e77bea1`（确认版设计与静态原型）。正式界面使用原型的视觉语言和五页结构，原型已归档至 `docs/archive/prototype/index.html`。所有数据来自运行中的 Go 后端，初始状态不填充展示用假数据。

| 模块 | 实现及验收范围 |
|---|---|
| 本地存储 | `internal/config`、`internal/store`：配置与密钥分离、权限、脱敏导入导出、SQLite WAL、四表及去重 |
| 五页控制台 | `internal/gui`：总览、话题、飞书与团队、MCP、设置；REST、SSE；真实 Windows WebView2 验收 |
| 飞书 | `internal/feishu`：官方 SDK WebSocket、OpenAPI Bot/群/成员/消息、授权文档读取；本地 TLS 测试服务验证，不连接真实团队 |
| 本地 MCP | `internal/mcpserver`：初始化、会话、11 项工具、取消、脱敏审计；真实离线程序验证 |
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
mise exec -- node --test frontend/tests/ui.test.mjs build/release.test.mjs
```

Windows 实际应用验收（使用临时离线数据目录，不读写真实协作配置）：

```bash
mise exec -- go build -o dist/kitchen-pass-dev.exe .
mise exec -- node scripts/smoke.mjs dist/kitchen-pass-dev.exe
mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke
mise exec -- go build -tags desktop_evidence -o dist/kitchen-pass-native-smoke.exe .
mise exec -- node scripts/native-smoke.mjs dist/kitchen-pass-native-smoke.exe docs/archive/evidence/native
```

`desktop_evidence` 只用于离线测试，会为本次 WebView2 进程打开本机调试端口。普通构建与发布脚本不使用该标签。

| 验收 | 状态 | 证据 |
|---|---|---|
| Go 全仓测试与 vet | VERIFIED | 上述 Go 命令，真实临时 SQLite 与本地测试 HTTP/TLS 服务 |
| Chromium 五页、输入交互、SSE、失败反馈、脱敏 | VERIFIED | `frontend/tests/ui.test.mjs`（API 契约替身） |
| Feed 生成与无效版本/资产拒绝 | VERIFIED | `build/release.test.mjs` |
| 实际 Go 二进制 HTTP、四工具 MCP、发送审批拒绝、端口重绑、退出 | VERIFIED | `scripts/smoke.mjs`，无真实外发 |
| Windows Wails WebView2 五页、主题持久化、真实审批卡片与拒绝、二次启动唤醒 | VERIFIED | `scripts/native-smoke.mjs`、[原生截图](archive/evidence/native/)；离线测试数据 |
| Windows 关窗驻留、呼出、正常退出 | VERIFIED | `internal/desktop/smoke/main.go`；实际 WebView2 窗口 |
| Windows 发布构建 0.1.0 与离线烟测 | VERIFIED | `dist/kitchen-pass-windows-amd64.exe`（本地生成，不入 Git） |
| GitHub Release 工作流 | INCONCLUSIVE | 配置从 `mise.toml` 安装 Go/Node，并运行 Go、vet、Windows Chromium 和 Feed 测试；未推送标签或执行流水线 |
| Windows ARM64 原生编译、macOS ARM64 headless 交叉编译 | VERIFIED | `GOOS=windows GOARCH=arm64 CGO_ENABLED=0 mise exec -- go build -o <temp.exe> .`；`GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 mise exec -- go build -tags headless -o <temp> .` |
| Mac 原生界面、签名及安装包热更新实机 | INCONCLUSIVE | 当前运行环境只有 Windows；不将交叉编译等同实机确认 |
| 真实飞书应用凭证、群权限、文档接入、Bot 对话 | INCONCLUSIVE | 未取得专门的联调应用和群授权；没有发送真实消息 |
| 真实本机 T3 MCP 发现 | VERIFIED（发现），INCONCLUSIVE（鉴权） | 临时数据目录中的开发构建运行 `POST /api/health/recheck`，真实发现本机端口 3773，三次直接 HTTP 连接均返回 T3 MCP HTTP 401；未获取或打印凭据 |
| T3 自动只读查证及跨设备执行 | NOT VERIFIED | 当前 T3 的权限模型未提供可证明的强制只读执行接缝；主动拒绝 |
| Windows 原生确认按钮（拒绝、接受、取消） | VERIFIED | `mise exec -- go run -tags desktop_smoke ./internal/desktop/smoke`；真实 Win32 测试窗口默认按钮为 No，接受/拒绝/取消均有正确返回。仅测试本进程模拟确认，不连接消息或更新业务；[原始输出](archive/evidence/native-confirm-results.txt) |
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

主控工作轨迹见 [decisions.tsv](decisions.tsv)。原始测试输出见 [test-results.txt](archive/evidence/test-results.txt) 与 [native-results.txt](archive/evidence/native-results.txt)。[契约替身截图](archive/evidence/contract/) 使用明确的本地测试数据，与真实原生离线截图分开保存。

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

- Windows 改用 Win32 `MessageBox` 的数值结果和 `MB_DEFBUTTON2`，不依赖本地化标签；真实测试窗口验证 No、Yes、默认焦点及取消后不重复弹框，见 [native-confirm-results.txt](archive/evidence/native-confirm-results.txt)。仅操作独立烟测进程内的指定测试窗口。
- macOS 确认窗口互斥保持到实际关闭回调，而非 HTTP 请求取消，仍待 macOS 实机验证。关联 MacBook Pro 环境未响应。
- 更新安装在原生确认前及确认后均检查忙碌状态；护栏提及标签不再为空，历史中本机 Bot 缺少姓名时回退配置名称。
- 飞书连接测试和同步团队仍串行持有配置事务锁以避免凭证或群配置在应用结果时变化，可能延迟其他设置操作，保留为已知低优先级权衡。
- 所有 Go、vet、Node 与 Windows 发布构建离线烟测重新通过，最终产物校验值见 [test-results.txt](archive/evidence/test-results.txt) 的原生确认修复后回归。

- 第三次独立复核由 Gemini 4 Neon High 在 `7f337e3` 完成，结论 VERIFIED。独立复跑 `go test -v -count=1 ./internal/desktop ./internal/gui` 和 `go run -tags desktop_smoke ./internal/desktop/smoke` 均退出 0，真实原生确认的 Yes、No、默认拒绝及取消测试通过，未发现新 Windows 阻断。
- macOS 静态复核发现，Wails Sheet 若通过非按钮方式关闭且未派发回调，可能持续保持确认互斥直到应用重启；仍需 macOS 实机复验。该情形不会授权外发或安装。

测试期间未发送真实飞书消息、未修改用户开机启动项、未执行真实更新安装，也未推送代码或触发发布。
