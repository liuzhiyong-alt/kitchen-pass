# 本机 T3 Code 0.1.16 验证记录

2026-12-20 [常用实例与飞书实测](ACCEPTANCE.md#local-integration)已通过 Supervised 配对、固定会话两轮投递、重启后继续原话题与平台回执检查。

2026-12-20 补验见[原生接入验收](ACCEPTANCE.md#native-a)。已用真实 T3 验证审批后自动取回、重开数据库恢复、共享会话排队、断连续取及三种工作区。

> 历史基线。下文强制只读限制属于旧版，当前方案以[原生授权决策](T3-PERMISSIONS.md)和[交付计划](IMPLEMENTATION.md)为准。

2026-12-19，macOS arm64。目的为验证[消息处理设计](DESIGN.md#message-processing)的外部依赖。检查了本机安装的 T3 Code Beta 和随应用分发的 t3 CLI。未修改 Kitchen Pass 程序，未连接飞书，未触发用户原有任务或向日常会话发消息。

## 前置实验结论

Read only 允许浏览，不可新建或发送。Supervised 可执行。已采用原生授权，完整的 Kitchen Pass 接入验证见[当前验收记录](ACCEPTANCE.md#native-a)。结构化输出仍需单独验收，当前使用按运行编号读取的正文。

## 环境与边界

- 常用实例的 runtime 报告 0.1.16，loopback 端口 3773。未带凭证的 MCP initialize 返回 HTTP 401，符合鉴权要求。CLI 可列出项目会话。没有提取个人凭证或改变常用实例的授权。
- 写入性实验启动同一安装包的独立服务，使用临时 T3CODE_HOME、临时本地 Git 仓库和独立 loopback 端口。通过临时配对和 OAuth 授权码 + PKCE 完成授权，协商 MCP 2025-06-18。只向新建测试会话提供回显任务，无用户项目正文。共 4 个会话、9 轮真实模型调用，提供商 codex，模型 gpt-6-luna。隔离了 T3 状态和测试项目，未隔离模型账户或证明系统级沙箱。
- [脱敏返回摘录](archive/evidence/t3-0.1.16.txt)保留等待结果、权限拒绝、队列、轮次与回答。结论限于该版本、提供商和本机环境。用户截图中的 Windows 任务未执行。

## 实测矩阵

| 场景 | 观察 | 产品影响 |
|---|---|---|
| 项目、会话和模型发现 | 两种授权均可完成初始化。只读下成功调用 t3_project_list、t3_thread_list、t3_thread_read 和 orchestrator_capabilities | 可建立选择器，工具清单与操作权限需分别检查 |
| 模型选择 | 空项目无默认模型时启动被拒，未公布模型也被拒。显式选择可用模型后成功。续聊不传模型，读回目标配置保持一致 | 缺默认值时要求选择，已有会话继承 |
| 只读及越权 | 只读调用 send 和 launch 返回 capability_denied。Supervised 向 CLI 创建的 full-access 测试会话发送返回 runtime_mode_escalation_denied | 置顶或已有会话仍需验证权限，禁止自动升级 |
| 新建与持续对话 | CLI 首轮、次轮均返回 maple-637。MCP 在独立目标上新建后第二轮复述 orchid-85371 | 两条链路分别验证。CLI 所建测试会话显示 full-access，不作为自动执行路径 |
| 同会话全新上下文 | 第三轮相同问题加 freshContext=true 返回 EMPTY，读回三轮历史仍在 | 验证该模型下的对话行为，不能推出工作区、外部记忆或文件隔离 |
| 重试和忙时排队 | 同一 clientRequestId 重发拿到同一第 4 轮 runId，下一条 queue 返回 queued，第 5 轮返回 QUEUE_OK | 按运行标识关联。未覆盖进程重启后的去重或跨设备并发 |
| 三种工作区 | root 使用 main。worktree 从本地 main 创建 codex/kp-lab。existing_worktree 使用前一步路径。两个会话均完成，Git 与 T3 投影确认共用同一工作树 | 仅在临时仓库验证。工作树不能提供权限隔离 |
| 结构化输出 | 传 outputSchema 后，wait 返回 completed 但没有 output。一次 untilOutput=true 等待 20 秒出现 completed 且 timedOut=true。助手正文有 JSON 文本。要求使用 t3_submit_output 的独立对照轮返回 UNAVAILABLE | 未通过结构化交付验收。普通文本可按 runId 从 read 的 items 取回。不得把任意末条消息或 JSON 字符串冒充协议输出 |
| 尚未验证 | Kitchen Pass 内建授权、话题映射与重启、权限撤销、工作区失效、主控二次分发、跨设备执行、真实飞书 | 继续按[实施计划](IMPLEMENTATION.md)分别验收 |

## 复核方法

1. 使用安装包 CLI 的独立数据目录、空仓库和空闲本机端口。运行 t3 serve 和 t3 project add 前确认 T3CODE_HOME 指向临时目录，不能指向日常实例。仅用测试项目，运行会消耗模型用量。
2. 在临时服务的 OAuth 授权页分别选择 Read only 和 Supervised。核对实际批准的级别，完成 initialize、notifications/initialized、tools/list。先做只读拒绝对照，再以 Supervised 在测试项目创建会话。
3. 指定当前提供商公布的模型，在 root 中发送一次性随机代号。随后两轮均询问「若能看到前文代号则只返回该代号，否则只返回 EMPTY」，分别设置 freshContext 为 false 和 true。用同一 threadId 和各自 runId 等待，再读回逐轮对照。
4. 使用仅含必填字符串 reply 且 additionalProperties=false 的对象 schema，对比 wait 的 output、timedOut 和 read 的同轮正文。重发相同请求校验 runId，再排入第二个独立请求。分别验证新建和复用临时工作树，核对分支、路径及运行结果。
5. 撤销临时授权并停止测试服务，清理临时状态。仅保存脱敏结果。真实飞书属于最后阶段。
