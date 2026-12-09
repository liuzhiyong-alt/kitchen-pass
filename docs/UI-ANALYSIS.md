# Magpie UI / 交互 / 动效解剖与 Kitchen Pass 设计规范

> 基于本机运行的 Magpie 桌面端实拍（`877×677`）与源码 `internal/gui/assets/app.css`、`index.html` 提取的像素级设计语言，用于指导 **Kitchen Pass** 桌面控制台原型与正式 Wails v3 前端实现。

---

## 1. 为什么 Magpie 看起来“简洁又高级”？（核心设计法则）

1. **一张安静的底色 + 极少层级**：浅色底 `#f4f4f6`（深色 `#1a1a1e`）上直接放纯白 `#ffffff`（深色 `#232327`）圆角卡片 `.list`，不叠三层阴影，也不给普通状态贴满屏彩色胶囊。
2. **高密度但不拥挤的桌面比例**：
   - 正文基准：`13px / 1.4`（不是网页常见的 14–16px）；
   - 列表主名：`13px`，`font-weight: 500`，`letter-spacing: -0.005em`；
   - 列表副文案：`11.5px`，`--muted`；
   - 代码与数字：`11.5px` 等宽字体 + `font-variant-numeric: tabular-nums`；
   - 分组小标题：`11px`，`letter-spacing: 0.04em`，`--muted`；
   - 列表行高：`min-height: 40px`，`padding: 5px 10px 5px 11px`，`gap: 9px`。
3. **圆角体系严格分层**：
   - 模态弹窗 `.dialog`：`14px`
   - 主列表卡片 `.list`：`12px`
   - 弹出菜单 `.pop`：`11px`
   - 数据表格容器 `.qt-wrap`：`10px`
   - 导航项 / 输入框 / 弹出按钮 / 分段外框：`7px` / `8px`
   - 滑块 / 小芯片 `.field`：`6px`
4. **标志性控件语言**：
   - **墨黑 / 亮白 Toggle 开关**：开启为 `#1c1c21`（深色 `#ededf1`），关闭为 `#d4d4dc`，比彩色开关安静十倍。
   - **Pop-up 选择器（`.field`）**：`height: 25px; padding: 0 6px 0 8px; border-radius: 6px; background: var(--pill)`，点击从按钮中点生长出毛玻璃弹出菜单 `.pop`。
   - **极简状态表达**：`● 已连接`、`运行中`、`200 · 0.4 秒` 直接用小圆点 + 语义文字，仅异常告警使用轻量琥珀徽章。

---

## 2. 六大核心组件与动效规范

| 组件 | 视觉与布局规范 | 交互与动效细节 |
|---|---|---|
| **侧边栏 & 展开子菜单** | 宽 `212px`，顶部放交通灯 + 侧栏切换 + 品牌；底部固定 `设置` 与 `● MCP 地址`。 | 主导航选中块（`.nav-top-hl`）使用 `240ms cubic-bezier(.22,1,.36,1)` 平滑滑移；子菜单（`.nav-sub`）带左侧 `1px` 细竖线，点击可平滑展开/折叠，箭头旋转 `90°`（底部设置向上展开 `-90°`）。 |
| **弹出菜单（`.pop`）** | `backdrop-filter: blur(24px)`，圆角 `11px`，阴影 `--shadow`，可选顶部搜索栏，菜单项高 `30px` 圆角 `7px`。 | 从触发按钮中点生长：`pop-fade .14s` + `pop-in .24s var(--ease-out)`（`translateY(-6px) scale(.94) → 1`）；关闭时 `.leaving` 缩回按钮（`150ms`）。 |
| **模态配置弹窗（`.modal`）** | 背景 `rgba(0,0,0,.28)` + `blur(8px)`；`.dialog` 圆角 `14px`，宽 `min(560px, 100%)`；顶栏 `.ehead` 与底栏 `.bar` 固定 `48px`，仅中间 `.ebody` 滚动。 | 打开时 `scale(.96) translateY(8px) → 1`（`200ms`），关闭淡出收缩；按 `Esc` 或点击遮罩关闭。 |
| **紧凑网格表单（`.editor`）** | `display: grid; grid-template-columns: fit-content(128px) minmax(0, 1fr); gap: 10px 14px; align-items: first baseline;` | 输入框 `height: 28px; border-radius: 7px`，聚焦 `border-color: var(--accent)`；保存成功后对应列表行触发 Magpie 同款绿光闪烁 `@keyframes flash`（`1.1s`）。 |
| **数据表格（`.qt-wrap`）** | 圆角 `10px` 纯白容器，`border-collapse: separate`，表头 `11px` 可点击排序（带 `↑/↓`），单元格 `padding: 8px 10px`，最后一行无底线。 | 支持与列表视图一键切换（`列表 / 表格` 分段控件），所有数值、耗时、轮次强制 `tabular-nums`。 |
| **视图切换与反馈** | 切换主视图轻微上浮淡入（`translateY(5px) → 0`，`220ms`）；按钮按下 `scale(.97)`；底部 Toast 停靠右下角不压正文。 | 全站遵守 `prefers-reduced-motion` 与设置页「减少动效」开关。 |
