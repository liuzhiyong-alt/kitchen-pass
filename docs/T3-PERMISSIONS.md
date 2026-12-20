# T3 消息处理的执行权限

范围为本机 T3 Code Beta 0.1.16 与 Codex CLI 0.179.0。当前结论是可以浏览和配置目标，执行遵循 T3 原生权限。[消息处理原型](archive/prototype/palettes/index.html)以暂停状态展示。未连接飞书，未向日常会话发消息。

## 三个不同的权限问题

1. **能不能发起一轮任务**。在[隔离实例实测](T3-VERIFICATION.md)中，Read only 令牌可查询会话，launch 和 send 均返回 capability_denied。Supervised 能启动任务，向 full-access 会话发送时返回 runtime_mode_escalation_denied。选择一个已置顶会话不会改变授权。参见 [T3 外部接入说明](https://github.com/pingdotgg/t3code/blob/main/docs/user/outside-agents.md)。
2. **这一轮默认能做什么**。本机 app.asar 中检索 codexRuntimeModeTurnDefaults 可见下表。紧随其后的参数合并逻辑在未显式提供 approvalPolicy 或 sandboxPolicy 时才采用相应默认值。这是安装包静态证据，尚未证明外部 MCP 调用者能设置这些字段，也不能证明实际每轮都采用默认值。其他提供商须单独验证。
3. **工具实际能读写什么**。临时 CODEX_HOME 和临时工作目录下运行 codex sandbox，显式设置 sandbox_mode 为 read-only。工作目录内和父目录的两个自建标记文件都可读，新建文件和连接测试用本机 TCP 监听端口均返回 EPERM。仅测了独立 CLI 的命令沙箱，未覆盖 T3、模型请求、外部 MCP、审批提升或子任务。全新上下文也不会隔离磁盘文件。

| T3 运行模式 | Codex 默认沙箱 | 审批方式 |
|---|---|---|
| approval-required | readOnly | untrusted，用户审核 |
| auto-accept-edits | workspaceWrite | on-request，用户审核 |
| auto | workspaceWrite | on-request，自动审核 |
| full-access | dangerFullAccess | 高权限，绑定时提示风险并由用户决定 |

## 已定方案

只复用本机 T3。浏览用现有授权，新建默认 Supervised，指定会话沿用其权限。用户启用前核对目标和共享上下文风险。本轮审批由用户在 T3 处理，Kitchen Pass 在原截止时间内自动续取原轮。目标已有其他待确认请求时不提交新问题。授权不足时提示重新授权，不改投、不提权。外发仍需 Kitchen Pass 本机确认。独立沙箱、专用实例、二次路由均不在本版范围内。

先验收四种会话策略、按轮读取、审批或拒绝、取消与目标失效，最后联调飞书。前述 CLI 实验仅记录观察，不再作为产品准入条件。
