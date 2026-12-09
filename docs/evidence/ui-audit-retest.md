# Kitchen Pass 全界面修复与逐项复测

## 结论

**原审查 UI-01～UI-25 全部已修改，并在本次定义的验证界面上通过复测（VERIFIED）。**

基线：`a0eefad`，原审查 25 项详见 [基线报告](ui-audit-baseline.md)。修复为当前工作区中的 JS/HTML/CSS 和回归测试；未修改确认版原型或扩大外部业务能力。复测环境：Windows 11 WebView2 158.0.4370.61、Chromium 本地隔离 API 契约、实际 Go 1.26.10 离线服务、macOS 26.3 ARM64 Wails 原生窗口。

本结论针对这 25 项的界面和行为，不承诺真实飞书连接、外发、实际升级安装、系统托盘所有菜单均已联调。契约测试中的数据明确是测试样本，不是生产业务数据。

## 1. 每项验收

| 编号 | 修复与复测的可观察结果 | 证据层级 | 状态 |
|---|---|---|---|
| UI-01 | installed → error 不留旧成功状态，显示具体失败和重试入口；12 种更新状态及按钮矩阵逐项断言。 | 浏览器契约；[失败截图](ui-audit/contract/audit-update-error.png) | 通过 |
| UI-02 | macOS 窗控区留出固定空间，不再受 Flex 压缩。侧栏/顶栏、普通/最小窗口实际净间距分别为 22/26 pt。 | macOS 原生 AX 和截图，见第 3 节 | 通过 |
| UI-03 | 删除弹窗出现并可取消；未确认不写入，确认后真实成员删除。 | 浏览器契约、Windows 原生 Go；[截图](ui-audit/native/09-delete-confirm.png) | 通过 |
| UI-04 | 总览“全部话题”清空分类、群筛选及搜索；显示全部话题，左侧高亮同步。 | 浏览器契约 | 通过 |
| UI-05 | 导入明确展示新增、替换、移除，取消无写入；确认写入真实配置；慢速预检取消、团队快照变化均无覆盖写入。 | 浏览器契约、Windows 原生 Go、真实离线服务；[截图](ui-audit/native/10-import-preview.png) | 通过 |
| UI-06 | 弹窗焦点进入、Tab 循环、Escape 关闭并恢复；话题 Enter 展开、菜单方向键选择；隐藏导航及折叠菜单不参与键盘焦点。 | 浏览器 CDP 键盘、Windows 原生弹窗焦点 | 通过 |
| UI-07 | 从总览点具体话题重置筛选和左栏，目标展开。 | 浏览器契约 | 通过 |
| UI-08 | 设置当前分组、内容及面包屑保持一致，更新胶囊直接定位更新；四组实际打开及重入。 | 浏览器契约、Windows 原生；[设置截图](ui-audit/native/06-settings-update.png) | 通过 |
| UI-09 | 顶栏改用布局流及窄窗独立导航行；800×540 深浅主题，更新及审批同时出现时对全部顶栏按钮中心做命中检测。 | Chromium macOS 平台模拟；[浅](ui-audit/contract/audit-min-light.png)、[深](ui-audit/contract/audit-min-dark.png)。原缺陷在此基线浏览器未复现，不能声称原生同场景先失败。 | 通过 |
| UI-10 | 800×540 长 Open ID 不挤压姓名和操作列，完整值有 title。 | 浏览器几何及文本断言；[截图](ui-audit/contract/audit-team-long-id.png) | 通过 |
| UI-11 | 聚焦输入 65536 时恢复真实已保存端口，未改变持久端口。 | 修复前 Windows 原生失败 → 修复后真实原生及真实 Go 通过；[截图](ui-audit/native/08-invalid-port.png) | 通过 |
| UI-12 | 无密钥时说明未配置，提供总览直接配置入口，后端设置另有独立入口。 | 浏览器契约、Windows 原生；[截图](ui-audit/native/08-first-credential.png) | 通过 |
| UI-13 | 清楚标注只测试已保存凭证；未保存草稿点击测试不发连接请求，提示先保存。 | 浏览器契约，没有触发真实连接 | 通过 |
| UI-14 | 凭证保存成功但指令写失败时明确提示部分成功；拒绝使用旧配置覆盖。 | 浏览器注入第二笔写失败，断言真实请求形状及用户可见反馈 | 通过 |
| UI-15 | 初始读取失败、已加载资源陈旧、SSE 断线和重连均持续提示；陈旧凭证不能编辑或保存，重连后可恢复。 | 浏览器 503、实际断开本地 SSE 并重连 | 通过 |
| UI-16 | 非总览页面有待确认数量和跳转入口，拒绝后入口消失；真实离线 MCP 审批拒绝返回错误结果，不发送消息。 | 浏览器契约、Windows 原生 Go；[截图](ui-audit/native/11-approval-global.png) | 通过 |
| UI-17 | 待拍板有主操作“在飞书中拍板”；从表格查看切换列表、展开并聚焦对应话题。 | 浏览器契约；[截图](ui-audit/contract/audit-topic-expanded.png)，未打开真实外部链接 | 通过 |
| UI-18 | 慢写时禁用写控件并有持续反馈；写入成功但 GET 刷新失败不会显示完全成功。 | 浏览器真实延迟与 503 契约样本 | 通过 |
| UI-19 | 侧栏显示 `MCP host:port`，完整 URL 保留在 title，几何检查不裁断。 | 浏览器、Windows 原生截图 | 通过 |
| UI-20 | 后端菜单有搜索、ACP/CLI 不可用及即将支持提示；群组有条数，无匹配明确反馈。 | 浏览器契约 | 通过 |
| UI-21 | 离开话题时保留用户展开的子菜单。 | 浏览器契约、原生截图 | 通过 |
| UI-22 | 等待安装顶栏有明确重启提示；最小窗口镜像和 Feed 标签不换行。 | 浏览器契约/几何；[截图](ui-audit/contract/audit-update-min.png) | 通过 |
| UI-23 | 快捷面板有版本号，退出冲突有数量及实际状态，未知状态明确不可用。 | 浏览器 409 契约，不真正强制退出活跃任务 | 通过 |
| UI-24 | 真实成员人数、相对时间、消息短时间及轮次三角警示；设备、本机、群类型和成员数无服务端字段时明示不可用，不伪造数据。 | 浏览器契约、Windows 原生截图 | 通过 |
| UI-25 | 分段选中属性，开关状态文字，禁止自动重启的清晰说明；键盘实际切换主题并断言选中。 | 浏览器 CDP 键盘、Windows 原生主题持久化 | 通过 |

## 2. 可重复的结果

- [修复前同一套最终浏览器测试输出](ui-audit-browser-before-final.txt)：32 个编号子用例中 2 通过、30 失败（Node 额外计 1 个失败父测试；真实 Go 未指定所以跳过）。两项 UI-09 浏览器基线已通过，原问题来自原审查场景，不造失败样本。
- [修复后最终浏览器测试输出](ui-audit-browser-after.txt)：32 个编号子用例全部通过，另计 1 个通过父测试、1 个真实 Go 离线测试，共 **34 通过、0 失败、0 跳过**。
- [Windows 原生修复前](ui-audit-native-before.txt)：实际离线应用五页可打开，非法端口恢复等待失败。
- [Windows 原生修复后](ui-audit-native-after.txt)：五页与设置四分组、二次实例唤醒、深色主题持久化、非法端口恢复、首次配置、删除确认和真实持久化删除、导入预览和确认写入、真实审批拒绝；退出码 0。WebView2 退出时有 `Failed to unregister class Chrome_WidgetWin_0. Error = 1412` 非阻断诊断，应用真实退出码仍为 0。
- [最终 Go、vet、原浏览器回归](ui-audit-final-checks.txt)：`go vet ./...`、`go test ./...`、`node --test internal/gui/uitest/ui.test.mjs` 全部通过。原有浏览器测试仍覆盖监听、话题暂停/恢复、SSE、排序、搜索、凭证脱敏、群管理、主题、更新与退出弹窗。仅调整了测试操作顺序和等待控件可用逻辑，以适应修复后真实禁用与设置分组交互，没有降低原断言。

复跑（在 Windows 当前仓库根的 Bash 中）：

```bash
go build -tags desktop_evidence -o dist/ui-audit/current.exe .
KITCHEN_PASS_OFFLINE_BINARY=./dist/ui-audit/current.exe \
KITCHEN_PASS_UI_SCREENSHOTS=./dist/ui-audit/contract \
node --test internal/gui/uitest/audit.test.mjs
node scripts/native-smoke.mjs dist/ui-audit/current.exe dist/ui-audit/native
go vet ./...
go test ./...
node --test internal/gui/uitest/ui.test.mjs
```

本次实际验证 Windows 构建 SHA256：`f89452954af36f1a35127586101d4d8bedb9592d0a8faeffd9fb08c52c40bc00`。`desktop_evidence` 用于独立临时 WebView2 调试会话，不是发布产物。

## 3. macOS UI-02 原生复测

独立执行者在链接的 MacBook Pro 上应用本次窗控 CSS，构建实际 macOS Wails ARM64 离线产品，通过 Accessibility API 测量实际控件矩形。四个场景均能原生点选展开/收起，修复前原始截图为 `/tmp/kp-ui-audit/native-window.png`。

| 窗口 | 实际大小（pt） | 系统全屏按钮矩形 | 侧栏切换按钮矩形 | 水平净间距 |
|---|---|---|---|---|
| 侧栏普通窗口 | 1159×779 | (240,136,16,16) | (278,124,26,26) | 22 pt |
| 顶栏普通窗口 | 1159×779 | (240,136,16,16) | (282,127,26,26) | 26 pt |
| 侧栏最小窗口 | 800×574 | (240,136,16,16) | (278,124,26,26) | 22 pt |
| 顶栏最小窗口 | 800×574 | (240,136,16,16) | (282,124,26,26) | 26 pt |

最小窗口请求尺寸为 800×540，系统实际返回 800×574。原生截图及原始 AX 日志保存在 **Mac 机器** `/tmp/kp-ui02-retest/`：`side-normal.png`、`top-normal.png`、`side-min.png`、`top-min.png`。Windows 工作区不伪造这些截图，也没有把它们误标为本机文件。远程临时 CSS 已恢复，原工作区已有修改未受影响，测试进程已退出。

[Mac 实机复测线程](t3-thread://v2/6f5e1d59-1e47-47bc-bdb6-288249653c9f/mcp:launch:b50de97e2c2d46d8439994a0da92406eb3d2d6406fb585098af964c5b2578056)

## 4. 独立评审与二次验证

首轮独立评审判定 NOT VERIFIED，发现 3 个阻断项：

1. 导入确认后异步预检中取消可能仍写入。修复为确认版本失效检查，增加慢预检取消、预览后配置变化的无写入断言。
2. 隐藏侧栏、折叠子菜单可能获得键盘焦点。使用 `inert` 排除，实际键盘逐次 Tab 验证。
3. 资源刷新失败仍能用陈旧配置覆盖凭证和指令。编辑和保存阶段验证读取结果及配置快照，分阶段写入检查指令变化；断开 SSE、503 与恢复路径均复测。

第二轮独立复核结论 **VERIFIED**，三个阻断项均关闭，没有新增阻断项。该轮执行 Node 本地契约测试 31 通过、0 失败、1 跳过（未启用真实 Go）；主线程随后扩大断言并对实际构建产物完成第 2 节最终验证。客户端快照保护不是服务端原子并发控制，本次未扩大到跨实例事务架构。

[首轮独立评审](t3-thread://v2/197ce315-5875-47a5-a0f2-b3f40947725b/thread:delegated-task:command%3Amcp%3Aa2ee7736-2026-4be6-bd84-98b186c7407c%3Adelegate-task%3A629cb7b9-a836-4ffb-b4c4-db570f6e921d) · [二次独立复核](t3-thread://v2/197ce315-5875-47a5-a0f2-b3f40947725b/thread:delegated-task:command%3Amcp%3Aa2ee7736-2026-4be6-bd84-98b186c7407c%3Adelegate-task%3A2c80f2cd-f100-4622-8729-0565b1a44041)

## 5. 验收边界

保留本地 loopback、只读执行限制、真实发送前的原生确认、安装前的原生确认、不自动重启等现有约束。未执行真实消息外发、生产飞书凭证连接、更新下载安装或开机自启修改；真实群类型/成员数、设备信息等字段仍不具备，不用虚构数据补齐。原生 macOS 本轮专测窗控 UI-02，其余行为由 Chromium 契约与 Windows 原生离线覆盖。未逐项执行系统托盘右键操作。未提交、未推送，也未修改用户原有文档与原型变更。
