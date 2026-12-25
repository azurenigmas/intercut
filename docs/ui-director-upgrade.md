# Intercut 桌面设计系统校准、导播交互与高能导出终稿

2026-12-24。终稿裁定，供 Pi DS 组实施。审核基线：当前工作区（HEAD `461af89` 加未提交的导播升级改动）；MyGo `v1.0.0-beta.15`（`go.mod` 固定，模块目录 `github.com/egoist/mygo@v1.0.0-beta.15`）。实现与验收参照[导播升级定稿](director-upgrade.md)和[验收记录](director-validation.md)。

本轮只定界与定接口，不改生产代码。铁律不变：纯本地、零分发；`CGO_ENABLED=0`；不改 `go.mod`/`go.sum`；不引入模型、依赖、网络请求或抓取；零 Emoji、零铅笔图标；任何新增组件、动效、交互只用 MyGo `v1.0.0-beta.15` 已有 API；四道切镜安全门（门1规划、门2双侧原声选缝、门3输出端复核、门4内容许可）不得削弱。

---

## 1. 最终裁决总览

保留 4 个交付方向：U1 高能与回看导出、U2 导播安全干预、U3 诊断时间轨升级、U4 设计系统硬化（含 Specimen 实验室实例）。U5 只在真实素材上做只读校准与规则回归，没有真值就以“样本不足”结案。

对 Neon 初稿做了 8 处关键修正：弃用 `Tab` 改 `N`；弃用 `OnKey/OnKeyUp` 长按改 `KeysDown` 响应式信号；拒绝为跳过放宽 `MinTurnMs`/回切冷却；新增按 ID 导出 API 而不是拿 `ExportReplayRange` 冒充高能；不新增 `ActionNotice`，复用 `ui.Toast` 的 `Action/OnAction`；删掉剪辑按钮的 5px 角标点；全屏态禁用 F9 与导播干预、不显示通知；导出目录改为用户目录而非工作区目录，打开目录改用 `mygo.Shell.OpenPath`。逐条依据见第 2 节，接口见第 3 节。

---

## 2. 裁决表

### 2.1 截图 10 项方法论

| 截图条目 | 源码核查结论 | 本轮裁决 |
| --- | --- | --- |
| 1. 先扫不合理交互、做流程优化 | 现有舞台有 6 处实际短板：无高能/回看导出入口；导播切人只有持久化“置顶”；诊断轨不展示 `DirectorReason` 与高能；`DelayOpen/QualityOpen` 互斥逻辑散在 `stage.go`、`shell.go`、`state.go`、`sources.go`、`wake()`；两个 Popover 样式重复手写；Pinned 只能写配置、没有临时聚焦 | 按 U1–U3 做，但删掉 Neon 的角标点、`ActionNotice`、全屏通知；不重排控制坞视觉结构，只加一枚按钮和一列提示胶囊 |
| 2. 图标库（Kubai Icons） | MyGo 无 Kubai；Intercut 已有 `internal/ui/icons`（24×24 线框，统一 1.75 描边，GPU 矢量），`TestIconsValidAndNoPencil` 已禁用 `pencil`/`pen` 图标 | 不引入外部图标包。本轮**零新增图标**：导出用现有 `Scissors`，打开目录用现有 `Folder`，高能类型用文字徽章，不画图标。新增 `TestNoInlineSVGOutsideIcons` 守卫：`internal/ui/shell` 与 `internal/ui/components` 非测试源码不得出现 `<svg`/`MustParseSVG` |
| 3. 组件库（Base UI + Shadcn CN + vibedesign 交互细节） | MyGo 已提供无头基座：`ui.ButtonBase`、`ui.PopoverBase`、`ui.TextInputBase`、`ui.Draggable`、`ui.ScrollView`、`plugins/glass`、`plugins/loading`；`internal/ui/components` 已是项目唯一组件源，`shell/design_test.go` 的 AST 门禁禁止 `shell` 直接写 `ui.ButtonBase(`、`s.Hex/RGBA`、`s.FontSize(数字)`、`s.Radius(数字)`、`ui.Transition{` 等 | 不推倒重建。只吸收 MyGo 原生可实现的细节：`PopoverBase` 的外点关闭/Esc/焦点归还、`ui.Toast` 的 `Action/OnAction/Timeout`、`Context.KeysDown` 的按住语义。不引入 Shadcn、React、Tailwind 或任何前端运行时 |
| 4. Design Token、全局变量、唯一可信源 | `internal/ui/theme` 已有 `Palette`（Oklab 6 色系、Stage 专色）与 `ui.Theme` 20 个原生 token 投影，`Store` 暴露 `Settings/Palette/Controls` 三个响应式源；`components` 已统一组件厚度 | 保留。只补 3 个舞台弹层宽度 token 到 `LayoutMetrics`（见 3.1）。不新增平行 token 体系，不在 `shell` 内建常量表 |
| 5. 4px 倍数间距 + 嵌套等距 | `theme.Space04/08/12/16/20/24/32` 为主网格，`Space02/06/10` 是既有的光学半步长，已在按钮横向内边距、图标文字间隙等大量使用 | **不做全仓间距重写**（改动面过大且现有测试按像素点击）。规则：新建的 `StagePopoverPanel`、`HighlightRow`、高能刻度、提示胶囊一律用 4 的倍数 token（`Space04/08/12/16/20/24`），不使用 `Space02/06/10` 作为容器 padding；弹层纵向 `Space12`、横向 `Space16`、子项 `Space08` |
| 6. 等距内缩圆角（Concentric） | `ControlMetrics.Concentric(outer, padding) = max(4*k, outer-padding)` 已实现（`internal/ui/theme/metrics.go:175`），`Scaled` 的 `InnerRadius` 与 `InsetWell` 已按同心关系取。其余多数嵌套直接写 `m.Radius`/`m.InnerRadius` | 保留公式不改；新组件按 3.1 规则取值：弹层外圆 `PanelRadius`，弹层内条目圆 `Concentric(PanelRadius, Space12)`，条目内紧凑按钮用 `ButtonRadius(InlineHeight)`。仅改造新建与本次替换的弹层，不扫全仓。加 `TestConcentricRadiusMatrix` |
| 7. 连续圆角（Squircle） | 已核实：MyGo 内部 `scene.Op.Continuous` 与 `internal/gpu/corners.go` 存在，但 `ui/paint.go` 写死 `const continuousCorners = runtime.GOOS == "darwin"`，Windows 渲染路径只画圆弧；`style` 包不暴露任何连续圆角属性 | **不可用，不做**。不自写 CPU 像素遮罩，不 fork/改 MyGo。在圆弧极限内用 `Concentric` + Liquid Glass 折射边 + 1px rim 达成同级质感 |
| 8. 移动端适配 | Intercut 是纯 Windows 11 桌面播放器，`compactStage` 处理窄窗与导播舱展开的紧凑切换，`UIFontSize` 12–20 缩放全部 metrics | 转为桌面响应式验收：640×500 最小窗、1280×800 标准窗、`UIFontSize=12/14/20`、导播舱开/合、紧凑态弹层宽度 `StagePopoverCompact`。动手端、Android 或触屏适配不做 |
| 9. 深色模式 | 只有 Starfield 暖曜石深色；`Daybreak` 是映射回 Starfield 的遗留枚举，`Appearance.Label()` 恒为“深色” | 维持现状，不做浅色主题 |
| 10. 中英 i18n | Intercut 无 locale 层，全部文案与 `tt.HasText("…")` 断言为中文；MyGo 的 i18n 工具在 Intercut 未使用 | **本轮不做**。新增文案留在所属 `shell` 文件的局部函数/常量，不再复制到别处，为将来独立 i18n 任务留单一位置。单列后续需求，不混进本轮 |

### 2.2 Neon 初稿模块 U1–U5

| 模块 | 结论 | 修订后的边界 |
| --- | --- | --- |
| U1 高能回看导出闭环 | 批准，缩窄 | 控制坞加“高能与回看”按钮（现有 `icons.Scissors`）；弹层读 `Highlights()`；行内“导出”调新增的 `ExportHighlight(id)`；快速普通回看用三个按钮直接调 `ExportReplay(15/30/60s)`；`F9` 只在舞台非全屏、实时态生效；结果/错误一律走现有 `ui.Toast`（含 `Action`），不新增 `ActionNotice`；删除 5px 角标点；导出目录由桌面端在用户目录下生成新目录（目录+同名 ZIP 由既有 `media.WriteReplay` 产出） |
| U2 导播即时干预 | 批准，方式修正 | 后端新增 `RequestSkipCurrent`、`SetTempFocus`、`ReleaseTempFocus`；跳过**不放宽任何驻留、冷却或选缝门槛**，只用既有 `firstRelay` 在合法 turn 里选最早可行接缝；临时聚焦只是本次求解的运行时 `Pinned` 覆盖，不写配置；快捷键 `N` 跳过当前、按住 `1–4` 临时聚焦，均不在全屏生效；实现用 `ui.Shortcut` + `Context.KeysDown`，不用 `Tab`、不用 `OnKeyUp` |
| U3 诊断时间轨升级 | 批准，数据走 `Monitor()` | 导播原因与高能刻度只放进 `Monitor()`（诊断开启才调用）；`ControlMonitor()` 保持原两字段零分配；悬停显示“主播 · 原因 · 文本”，刻度点击调 `ExportHighlight(id)` |
| U4 设计系统硬化 | 批准，范围收敛 | `theme` 只加 3 个宽度 token；`components` 只加 `StagePopoverPanel`、`HighlightRow`；`specimen.go` 加预览卡；AST 门禁只加不破现有代码的新规则；不做全仓圆角/间距清扫；不新增图标 |
| U5 真题校准 + SenseVoice 情绪探测 | 批准为只读验证 | 用 B 站 `BV1Z81QBXESa` 准备本地素材做离线与静音回环校准，发现真实误判才以纯 Go 规则 + 回归负例修正，不改阈值方向、不放宽安全门、不加模型；SenseVoice 的 `emotion/event` 只做实验记录，不接线上评分 |

### 2.3 Neon 提出的 5 个待决问题

1. **i18n**：本轮纯中文，不做双语切换。
2. **连续圆角**：确认不可用。Windows 上没有 squircle 渲染路径；不自写遮罩、不改 MyGo。
3. **1–4 长按 vs 定时聚焦**：采用“按住聚焦、松手归还”，但不靠 `OnKeyUp`。MyGo `Context.KeysDown()` 是窗口级响应式信号，Windows 在 `WM_KILLFOCUS` 发 `SurfaceBlur` 后 `platform.HeldKeys` 清空全部按住键，信号随之变空，UI 的 `ui.Watch` 必然执行释放；再加 30 秒硬上限与组件卸载/离开页面释放。不做“按一下锁 15 秒”的模式（多一个看不见的定时状态，且与“松手归还”直觉相反）。
4. **`Tab` 跳过边界**：`Tab` 否决，`MinTurnMs` 放宽否决。改用 `N`，且跳过只提交“优先切走”的合法首跳选择，驻留、回切冷却、`relaySeam`、`splice` 复核全部保持原值；8 秒（按节目渲染样本计）内无合法句末则自然失效。
5. **Pi DS 分包**：按第 5 节 4 包（A 设计基座 / B 导播后端 / C 舞台外壳 / D 桌面绑定与文档），文件互不重叠。

---

## 3. 对 Neon 初稿的剔除与修正（源码依据）

| # | Neon 初稿写法 | 终稿裁决 | 依据 |
| --- | --- | --- | --- |
| 1 | `Tab` 触发跳过，并称与焦点遍历不冲突 | 改为 `N` | MyGo `ui/input.go` 的 `engine.key` 顺序是：焦点链 `OnKey` → `Shortcut` → `KeyTab && moveFocus` 焦点遍历。窗口级 `Shortcut(0, ui.KeyTab, …)` 会吞掉 Tab，使导播舱按钮、Popover 内控件无法用 Tab 遍历；`ui.PopoverBase` 文档明确“Tab goes through the panel after the anchor” |
| 2 | 用 `OnKey`/`OnKeyUp` 检测 `1–4` 按住，并做“失焦/心跳”三重保险 | 改用 `Context.KeysDown()` 响应式信号 + `ui.Watch` | `OnKey`/`OnKeyUp` 只沿聚焦链分发（`engine.keyReleased`/`key`），舞台无聚焦元素时不触发、切焦点会丢 `OnKeyUp`；`ui/inputmore.go` 的 `KeyDown/KeysDown` 是窗口级响应式信号，且 `internal/platform/heldkeys.go` 与 `internal/windows/surface.go`（`wmKillFocus` → `SurfaceBlur`）已保证窗口失焦时清空。`ui.Tester` 提供 `KeyPress/KeyRelease/SetFocused(false)` 可测 |
| 3 | 跳过时“放宽被否决源的 `MinTurnMs` 与回切冷却”，0.75–8 秒内找最早静默缝 | 不放宽任何门槛；改为在既有合法 `turn` 里选最早 `videoAt` | `relaySeam` 只保证双侧静默与 `pauseRisk <= 1`，句内逗号停顿也能通过；放宽驻留会把“句末换人”变成半句腰斩。且既有定稿写明“加分不能创造新边”。`firstRelay`（含 `handoff` 的驻留、回切加 `CommitHorizonMs`、`relayClockStable`、`usable`）已完整保住门 1/门 2 |
| 4 | 时间轨刻度点击“直接导出该条高能（调用 `ExportReplayRange`）” | 新增 `Session.ExportHighlight(ctx, id, directory)`；刻度与行内导出都用它 | `ExportReplayRange` 是普通回看：无 `Meta`、无 `Markers`、不校验高能授权、不标 `exported`。用它导出会丢失 `director_reason` 标记并破坏“已导出”去重 |
| 5 | 扩展 `NoticePanel` 为 `ActionNotice` | 不新增组件，用 `ui.Toast{Action, OnAction, Timeout}` | MyGo `ui/toast.go` 的 `Toast` 已有 `Action/OnAction/OnClose/Timeout`，`preferences.go` 已有“撤销”动作先例，`components.ToastCard` 已统一外观 |
| 6 | 剪辑按钮右上角 5px 静态点提示未导出高能 | 删除 | 需要周期性调用 `Highlights()`（会做导出预检与深拷贝）；且“留有未导出”“当前可导出”语义不同，点可能误导。按钮始终可用，打开弹层时实时取数即可 |
| 7 | 全屏按 `F9`、弹通知 | 全屏不注册 `F9`/`N`/`1–4`，不弹通知 | `stageView` 只在 `Page==Stage && nav.stage>=.9 && !FullScreen` 时挂载，`stageView` 内的 `Shortcut` 会随卸载清理；`import.go` 的 Toast 视口本身 `.Hidden(st.FullScreen.Get)`，全屏保持零干扰 |
| 8 | 默认导出到 `<工作区目录>/exports/…`；打开目录自写 `explorer` | 桌面端在 `%USERPROFILE%\Videos\Intercut` 下建新目录；打开目录用 `mygo.Shell.OpenPath(path)` | 工作区即程序目录/仓库目录，可能只读；`mygo/modules.go` 提供跨平台 `Shell.OpenPath`（Windows 走系统文件管理器），无需 `exec`、无引号问题 |
| 9 | “仅额外同步一个 `HighlightCount` 到 `ControlMonitor`” | 不碰 `ControlMonitor`；新增 `ProgramMonitor.Marks`，只由 `Monitor()` 填充 | 既有定稿要求 `ControlMonitor()` 零克隆、`sameMonitor` 保持 `slices.Equal`；`Marks` 用可比较结构体，`sameMonitor` 追加 `slices.Equal(a.Marks,b.Marks)`，`ControlMonitor` 不读高能索引 |
| 10 | 状态机用 `StagePopover` 枚举直接传 `PopoverBase` | 枚举 + 单控制器，三个 `*ui.Signal[bool]` 仍是 `PopoverBase` 的入参 | `ui.PopoverBase(anchor, open *Signal[bool], …)` 只接受 bool 信号，外部关闭（点外、Esc）走 `open.Set(false)`。让 `setPopover/togglePopover` 统一写三个信号，`PopoverBase` 自己关时枚举由 `popover()` 实时读回 |
| 11 | `StagePopoverPanel` 允许调用方传任意宽度 | 宽度只从 `theme.DefaultLayout` 三个 token 取（360/304/224） | 避免在 `shell` 重新写魔法数，符合 `TestDesignBoundaries` 精神 |
| 12 | 补齐 `Sparkles/Bookmark/SkipForward/FolderOpen` 等图标 | 不加图标 | 现有 `Scissors/Folder/Activity/Refresh/X` 足够；新增图标反而扩大审查面 |
| 13 | 所谓“其余大量嵌套面板写死 `m.Radius` 全部扫改” | 只改本次新增与替换的弹层与行 | 全仓清扫无验收收益，触碰 `preferences.go`、`dock.go` 卡片等高风险区域 |
| 14 | `tt.Untracked()` 为空作为全壳约束 | 只在新组件独立渲染测试中断言；全壳测试不全局断言 | `Untracked()` 报告整个 Tester 生命周期内所有未跟踪读，含既有页面代码，无法据此区分新增代码 |

---

## 4. 精确接口与状态契约

### 4.1 `internal/ui/theme`

`internal/ui/theme/metrics.go`：

```go
// LayoutMetrics 追加（DefaultLayout 赋值）
StagePopoverCompact float32 // 224，紧凑舞台（compactStage）弹层宽
StagePopoverNarrow  float32 // 304，清晰度弹层宽
StagePopoverWide    float32 // 360，播放延迟与高能回看弹层宽
```

- `Concentric(outer, padding)` 不改公式：`max(4*k, outer-padding)`，`k = Scale`；`outer`、`padding` 均为已乘 `k` 的 DIP。
- 调用规则：
  - 舞台弹层外圆：`m.PanelRadius`；
  - 弹层内条目（`HighlightRow`、可点击行）圆角：`m.Concentric(m.PanelRadius, m.Space(theme.Space12))`；
  - 条目内紧凑按钮：`m.ButtonRadius(m.InlineHeight)`；
  - 折叠时间轨：收起 `4*k`，展开 `m.InnerRadius`（现状保留），展开后的内段用 `m.Concentric(m.InnerRadius, theme.Space04*m.Scale)`。
- 间距规则：新组件容器 padding/gap 只用 `Space04/08/12/16/20/24`（乘 `m.Space`）；`Space02/06/10` 只允许既有代码沿用，新代码不引入。

必测（`internal/ui/theme/theme_test.go`）：`TestConcentricRadiusMatrix`。对 `fontSize ∈ {12,13,…,20}`、`outer ∈ {12k, 18k, 21k}`、`padding ∈ {0,4k,6k,8k,12k,16k,24k}` 断言返回值等于 `max(4k, outer-padding)`，且 `4k <= r <= outer`；并断言 `Scaled(14).InnerRadius == Scaled(14).Concentric(Scaled(14).Radius, (theme.Space02+theme.Rim)*1)`。

### 4.2 `internal/ui/components`

新增文件 `internal/ui/components/stage_replay.go`。包内不导入 `internal/live`，只接原始字段。

```go
package components

// StagePopoverPanel decorates the root element MyGo's PopoverBase passes to
// its callback: Liquid Glass tier 0.25, vertical layout, 12/16 padding scaled
// by ControlMetrics, 8 gap, concentric PanelRadius, motion.Popover enter/exit.
// Callers add children in the same callback scope afterward, as stage.go does
// for Delay/Quality today.
func StagePopoverPanel(panel ui.Element, st *theme.Store, width func() float32) ui.Element

type HighlightRowOptions struct {
	Label    string      // 类型徽章文字：“高能爆发”或“毒奶反转”
	Evidence string      // 证据短语，已由调用方格式化
	Age      string      // 距今年龄文字，如“12 秒前”，调用方用 tnum 排版
	Busy     func() bool // 导出中禁用“导出”按钮；可为 nil
	OnExport func()      // 点击“导出”
}

// HighlightRow renders one certified highlight: badge + label, muted evidence
// and age, compact “导出” button. Radius = Concentric(PanelRadius, Space12).
func HighlightRow(st *theme.Store, opts HighlightRowOptions) ui.Element
```

实现约束：

- `StagePopoverPanel` 样式必须与现有 `stage.go` 的 Popover 一致：`GlassPanel(panel, st, .25)`、`s.Direction(s.Vertical)`、`s.Padding(m.Space(12), m.Space(16))`、`s.Gap(m.Space(8))`、`ui.Animate(motion.Popover)`、`s.Enter(s.Opacity(0), s.Y(m.Space(6)), s.Scale(0.96))`、`s.Exit(s.Opacity(0), s.Y(m.Space(4)), s.Scale(0.97))`、`s.Dynamic` 中 `s.Width(width())` 与 `s.Radius(m.PanelRadius)`。
- `HighlightRow` 只用 `components.Button`（`SubtleButton`、`CompactButton`、`Round: true`）、`components.Label`、现有 `theme` token；不直接写颜色/字号/圆角数字。布局：水平、`Align(Center)`、`Gap(Space08)`、`Padding(Space08, Space12)`、背景 `p.Stage.Card`（无值时 `p.Stage.Track`）、`Radius = m.Concentric(m.PanelRadius, m.Space(theme.Space12))`；左侧两行：标题 `TextLabel` 中等字重，次行 `Evidence + " · " + Age`、`TextCaption`、`tnum`；右侧导出按钮 Label `"导出"`，Tooltip `"导出该条高能"`，`Disabled: opts.Busy`。
- 不新增 `ActionNotice`、不修改 `NoticePanel`。
- `components/design_test.go` 追加：渲染 `StagePopoverPanel` + `HighlightRow` 的独立 Tester（12/14/20 三档字号）无 `tt.Untracked()` 记录、`OnExport` 点击一次。

### 4.3 `internal/ui/icons`

- 不新增图标、不改 `All()`、不改现有 SVG。
- 新规则只进测试：`internal/ui/shell/design_test.go` 增 `TestNoInlineSVGOutsideIcons`，扫描 `internal/ui/shell/*.go`、`internal/ui/components/*.go` 非测试文件，命中 `<svg` 或 `MustParseSVG` 即失败（现状为 0 处）。

### 4.4 `internal/live`

#### 4.4.1 导播安全干预 API

```go
// SkipAck is the synchronous answer to RequestSkipCurrent. Accepted means the
// request was recorded for the programme goroutine; it does not promise a cut.
type SkipAck struct {
	Accepted bool
	Reason   string // 不成功时的中文原因（供通知直接显示）
}

// FocusLease identifies one held runtime focus. Token 0 means none.
type FocusLease struct {
	Token  uint64
	Caster string
}

func (s *Session) RequestSkipCurrent() SkipAck
func (s *Session) SetTempFocus(casterID string) FocusLease
func (s *Session) ReleaseTempFocus(l FocusLease)
```

`Session` 新增字段：

```go
skipReq  atomic.Uint64 // UI 递增；只在 RequestSkipCurrent 写
skipDone atomic.Uint64 // 节目线程确认；只由节目线程/ resetOutput 写（二者同一线程）
focusMu  sync.Mutex    // 叶子锁：只保护下面两个字段，持有期间不得再取任何锁
focusCaster string     // 运行时临时聚焦主播 ID；不写 config、不写 s.roster、不触发 Save
focusToken  uint64
```

`RequestSkipCurrent` 语义（按顺序检查，全部只读原子/短锁）：

1. `s.ctx.Err() != nil` → `{Reason: "会话未运行"}`；
2. `!s.Ready() || s.AppliedDelay() <= 0` → `{Reason: "当前不是多路延迟导播"}`（单路直看、切换延迟途中、非比赛单源直看均落此）；
3. `s.mu.RLock` 查 `s.roster` 任一 `Pinned` → 解锁后返回 `{Reason: "已固定主播，请先取消置顶"}`；
4. `focusMu` 查 `focusCaster != ""` → `{Reason: "临时聚焦中"}`；
5. `s.skipReq.Add(1)`，返回 `{Accepted: true}`。是否真有合法句末由节目线程在规划时判断；没有就不切，8 秒后失效，UI 不承诺“已切换”。

`SetTempFocus(casterID)`：空串或已取消/未运行时返回零值；否则在 `focusMu` 下递增 `focusToken`、写 `focusCaster`，返回 `FocusLease{Token, Caster}`。`ReleaseTempFocus(l)`：`l.Token == 0` 直接返回；`focusMu` 下仅当 `focusToken == l.Token` 时清空 `focusCaster`（旧租约不会释放新租约）。

节目线程（`programme`）新增字段与常量：

```go
type skipIntent struct {
	source  string // 发起请求时在播的源 ID
	issued  int64  // p.rendered（48 kHz 节目样本）
	expires int64  // issued + 8*media.LiveRate
}

const steerSkipWindow = 8 * media.LiveRate
const steerFocusMax   = 30 * time.Second // 仅 UI 兜底；后端不做墙钟过期

// programme 字段（*p = programme{...} 会清零，符合 reset 语义）
skip        *skipIntent
focusCaster string
```

节目循环每 tick 在 `p.prepare()` 之前调用 `p.syncSteering()`：

```go
func (p *programme) syncSteering() {
	s := p.session
	if req := s.skipReq.Load(); req != s.skipDone.Load() {
		s.skipDone.Store(req)
		if p.delay > 0 && p.active != nil {
			s.focusMu.Lock()
			focusing := s.focusCaster != ""
			s.focusMu.Unlock()
			if !focusing {
				p.skip = &skipIntent{source: p.active.source.profile.ID, issued: p.rendered, expires: p.rendered + steerSkipWindow}
			}
		}
	}
	s.focusMu.Lock()
	p.focusCaster = s.focusCaster
	s.focusMu.Unlock()
	if p.skip != nil && (p.active == nil || p.active.source.profile.ID != p.skip.source || p.rendered > p.skip.expires) {
		p.skip = nil
	}
}
```

`resetOutput()` 内、`*p = programme{...}` 之前必须 `s.skipDone.Store(s.skipReq.Load())`（丢弃重置前未消费的请求，防止旧请求在新输出代重放）；`*p` 替换本身会清掉 `p.skip` 与 `p.focusCaster`。`splice` 成功末尾 `p.skip = nil`（任意换人/切档/桥接成功都消费请求）；`dropLookahead` 也置空。

**临时聚焦的接入点**（`programme.plan`，不新增过渡类型）：

- 进入 profile 循环前统计 `configPinned`：任一候选源 `src.profile.Pinned` 为真；`focus := ""`，仅当 `!configPinned` 时 `focus = p.focusCaster`。
- profile 构造：`Pinned: meta.Pinned || (focus != "" && id == focus)`。
- 命中 pinned 分支后：`best = p.handoff(rules, byID[id], tracks[id], director.LiveTurn{}, normalStart)` 保持原样；若 `best != nil`，命名：
  - `focus != "" && id == focus && !configPinned` → `best.reason, best.mask = ReasonUserFocus, EvidenceNone`；
  - 否则 → `ReasonPinned, EvidencePinned`（原逻辑）。
- 目标不在 `byID`（未通过候选/版本/内容门）时不会成为 `profiles` 的 pinned，规划自然回落到普通分支；目标失格、静音、掉线、被替换时不会切。目标就是当前在播源时 `handoff` 因 `src == p.active.source` 返回 nil，无动作。
- 不修改 `director`、`scheduler.go`、`config`、`roster`，不调 `storeWorkspace`/`Save`。
- 进入与退出都走既有 pinned 路径：`readyToPlan`（`MinTurnMs` 剩余 ≤3s 或句末在 3s 内）+ `handoff`（驻留、`earliest`、`relaySeam`、`quietRange`、`pauseRisk`、`clearLead`、`relayClock*`、`candidate`、`usable`）+ `splice` 复核。释放租约后，下一次 plan 恢复普通 MPC；不会硬切。

**跳过的接入点**（`programme.plan` 的 MPC 分支）：

```go
// skipPath returns the earliest legal first hop to a different speaker among
// the scheduler's turns. It calls firstRelay exactly as relayPath does for a
// first hop, so dwell, return cooldown, sentence coverage, relaySeam, clock
// stability, content candidacy and usable() checks are unchanged.
func (p *programme) skipPath(c cutPolicy, turns []director.LiveTurn,
	sources map[string]*source, tracks map[string]*tracking,
	segments []director.Segment, start, end int64) (*transition, director.LiveTurn, bool)
```

规则：

- 仅当 `p.skip != nil && p.skip.source == p.active.source.profile.ID` 时启用；遍历 `turns`，跳过 `to.CasterID == active`、`to.StartMs*48 <= p.skip.issued`、`src == nil || in == nil || !relayClock(in)`；对每个候选调 `p.firstRelay(c, to, src, in, segments, start, end)`；取 `n.videoAt` 最小者，同值取 `to.StartMs` 小者再取 turn 顺序。
- 有结果：用该 `transition` 与 turn 替换 `relayPath` 的 `best/chosen`，并设 `best.reason, best.mask = ReasonUserSkip, EvidenceNone`。**随后不得再被 `mpcReason` 覆盖**（现有代码在 relayPath 后无条件写 reason，需改为“skip 命中则不覆盖”）。
- 无结果：保留 `relayPath` 原结果与 `mpcReason`；`p.skip` 不立即清空，下一 tick 再试，直到成功切走、8 秒到期、在播源改变或重置。
- 不改 `relayPath`、不改 `scheduler`、不改 `MinTurnMs`、不改回切冷却、不改 `media.Budget`。
- 四道门保持：门1（只选 `LiveTurns` 的合法 turn + `firstRelay`）、门2（`handoff`/`relaySeam` 原样）、门3（`splice` 原样）、门4（`byID/tracks` 只含通过资格与版本检查的候选，`invalidateContent`/`acceptsTransition` 原样）。

并发与锁顺序：

- 新增 `focusMu` 为叶子锁，任何路径持有它时不再取其他锁；`RequestSkipCurrent` 的 `mu.RLock` 在取 `focusMu` 之前已释放。
- 不改既有 `presentMu → mu`、`mu → telemetryMu` 顺序；节目线程不调用 UI，不取 `replayMu`。
- `SetTempFocus`/`ReleaseTempFocus`/`RequestSkipCurrent` 可从 UI goroutine 任意调用；`skipReq`/`skipDone` 为原子，`focusMu` 只在两行内持有。
- `RequestSkipCurrent` 不写节目状态；`syncSteering` 是唯一把请求转成 `p.skip` 的地方。

#### 4.4.2 原因码与兼容

`internal/live/highlights.go` 新增：

```go
ReasonUserSkip  = "user-skip"
ReasonUserFocus = "user-focus"
```

- `cut.reason` 保持 `"mpc"`（二者 transition 的 `mode` 均为 `"mpc"`，`recordCut` 写 `n.mode`），旧审计的 `reason=="mpc"` 统计不变。
- `director_reason` 写 `"user-skip"` / `"user-focus"`，`evidence_tags` 为空（`mask = EvidenceNone`，`maskTags` 不新增 tag），`bonus = 0`。
- `reasonBit` 对两者返回 `EvidenceNone`（不改 `Evidence*` 位图，避免触碰 trace/索引证据语义）。
- `replay_export.go` 的 `markerReason` 白名单追加 `ReasonUserSkip, ReasonUserFocus`，使落在导出片段内的此类切点仍写入 `premiere.xml`/`timeline.json` 标记。
- `cmd/intercut-review` 无需白名单：`cut_reasons`/`heard_cut_reasons` 按字符串计；旧 trace 无新原因照常读。保持 `-strict` 全部原有失败条件。

#### 4.4.3 导出 API 与忙错误

```go
// ErrReplayBusy is ErrReplayBusy exported for UI classification.
var ErrReplayBusy = errReplayBusy // internal/live/replay.go 既有变量

// ExportHighlight exports one specific, currently usable, unexported
// highlight by ID. It never substitutes another candidate. Not found,
// already exported, outside the 60 s window or material-unavailable all
// return an error wrapping ErrHighlightUnavailable; busy returns ErrReplayBusy.
func (s *Session) ExportHighlight(ctx context.Context, id uint64, directory string) (HighlightExportResult, error)
```

- 实现：把 `ExportLatestHighlight` 主体抽为 `exportHighlightLocked(ctx context.Context, directory string, onlyID uint64) (HighlightExportResult, error)`；`ExportLatestHighlight` 仍先 `TryLock`、校验 ctx/空目录/`CheckReplayDestination`/`filepath.Abs`/`replayFormat` 再调之（`onlyID = 0`）；`ExportHighlight` 同序校验后传 `onlyID = id`。在 `events := s.Highlights()` 后若 `onlyID != 0` 过滤为 `ev.ID == onlyID` 的单元素切片（不存在则 `ErrHighlightUnavailable`）。其余候选排序、主/备候选、`highlightContinuityBounds`、`planHighlightExport`、`authorizeHighlightAfterFailures`、`exportReplayLocked`、`markHighlightExported` 全部复用不改。
- 保持 `replayMu.TryLock()` 最外层一次、`ErrNoHighlight` 语义只属于 Latest（无任何记录时）、零候选/失败不创建目录与 ZIP。
- `ExportReplay`/`ExportReplayRange`/`ExportLatestHighlight` 行为逐位不变，既有测试必须全绿。

#### 4.4.4 `Monitor()` 高能刻度与 `ControlMonitor()` 零开销

`internal/live/monitor.go`：

```go
// ProgramMark is one certified highlight in programme milliseconds on the
// output clock. All fields are comparable so sameMonitor can slices.Equal.
type ProgramMark struct {
	ID         uint64
	Kind       string
	PeakMS     int64
	Exported   bool
	Exportable bool
	Tags       string // "," + strings.Join(ev.EvidenceTags, ",")，仅作悬停说明
}

type ProgramMonitor struct {
	// existing fields unchanged
	Marks []ProgramMark
}
```

- `Monitor()` 在返回前调用 `for _, ev := range s.Highlights()` 填 `Marks`（`PeakMS = ev.PeakSample/48`，`Tags = strings.Join(ev.EvidenceTags, ",")`）。`Highlights()` 自带导出预检，因此只在诊断开启（桌面循环 `diag == true`）以 250 ms 周期调用；不做缓存、不改 `Highlights()`。
- `ControlMonitor()` 一字不改，仍只返回 `AppliedDelay` 与 `Direct`；`Marks` 为零值。
- `sameMonitor` 追加 `&& slices.Equal(a.Marks, b.Marks)`（`ProgramMark` 可比较）。
- 新增 `func (s *Session) HeardSample() int64 { return s.heardUpper() }`，供回看弹层计算 `Age`（仅打开弹层时 1 Hz 调用，不进监控循环）。

### 4.5 `internal/ui/shell`

新增文件：`replay.go`（导出服务、弹层内容、通知、路径动作）、`steering.go`（快捷键、租约、提示）。修改：`state.go`、`stage.go`、`shell.go`、`program_monitor.go`、`sources.go`、`dock.go`（仅 `OnAirBar` 聚焦强调，如需）、`specimen.go`、`design_test.go` 及测试。

#### 4.5.1 弹层状态机（单控制器）

```go
type StagePopover uint8

const (
	PopoverNone StagePopover = iota
	PopoverDelay
	PopoverQuality
	PopoverReplay
)

func (st *State) popover() StagePopover
func (st *State) setPopover(p StagePopover)   // 只改信号，不触发音效、不读其他信号
func (st *State) togglePopover(p StagePopover)
```

- `State` 保留 `DelayOpen`/`QualityOpen *ui.Signal[bool]`，新增 `ReplayOpen *ui.Signal[bool]`；`NewState` 初始化为 false。三者仍是 `ui.PopoverBase` 的 `open` 参数。
- `popover()` 按 `DelayOpen → QualityOpen → ReplayOpen` 顺序 `Peek()` 返回第一个为真的枚举；`setPopover(p)` 把三个信号分别设为 `p == 对应值`，保证任意时刻至多一个为真。
- 全仓非测试代码中，除 `state.go` 的 `setPopover` 外禁止出现 `DelayOpen.Set(`/`QualityOpen.Set(`/`ReplayOpen.Set(`（AST 门禁见 4.5.6）。`PopoverBase` 外部关闭（点外/Esc）会自己把对应信号设为 false，`popover()` 立即反映为 `PopoverNone`。
- 所有旧写点改为控制器：`stage.go` 的 `toggleDelay`/`toggleQuality` → `togglePopover`；`Delay`/`Quality` 弹层内选项点击关闭 → `setPopover(PopoverNone)`；`state.go` 的 `setPage`（离开 Stage）、`setDock(open=true)`、`state.go` 的 `setDock` 与 `stage.go` 的 `fullscreen(true)`、`sources.go` 的 `storeWorkspace`（源数 <2）→ `setPopover(PopoverNone)`；`shell.go` 的 Esc 分支把 `DelayOpen`/`QualityOpen` 两 case 合并为 `case st.popover() != PopoverNone: st.setPopover(PopoverNone)`（位置不变，仍在 `FullScreen` 之后）；`wake()` 的空闲条件与 `chromeState` 改为 `st.popover() == PopoverNone`；`stageShortcutAllowed` 增加 `&& st.ReplayOpen.Peek() == false`。

#### 4.5.2 服务注入与状态字段

```go
// ReplayService is the narrow surface the stage uses from the live session.
type ReplayService interface {
	Highlights() []live.HighlightEvent
	HeardSample() int64
	ExportLatestHighlight(ctx context.Context, directory string) (live.HighlightExportResult, error)
	ExportHighlight(ctx context.Context, id uint64, directory string) (live.HighlightExportResult, error)
	ExportReplay(ctx context.Context, duration time.Duration, directory string) error
	RequestSkipCurrent() live.SkipAck
	SetTempFocus(casterID string) live.FocusLease
	ReleaseTempFocus(lease live.FocusLease)
}
```

`State` 新增（均导出，供 `cmd/intercut` 注入）：

```go
Replay       func() ReplayService          // 返回当前 Session 或 nil
Post         func(func())                  // 把回调投递到 UI 线程；nil 时直接调用
NewExportDir func(kind string) (string, error) // kind 为 "highlight" 或 "replay"；返回尚不存在的目录绝对路径
OpenPath     func(string) error            // 用系统文件管理器打开目录
```

`State` 新增加内部状态：

```go
exportBusy *ui.Signal[string] // "" | "highlight" | "replay"
SteerHint  *ui.Signal[string] // 顶部“句末换人”等提示文案
TempFocus  *ui.Signal[string] // 正在临时聚焦的主播 ID，空为无
focusLease live.FocusLease
stopFocusCap func()
toast      func(ui.Toast) string // View 每帧写 c.AddToast；UI 线程调用
```

导出状态机：

- `beginExport(kind) bool`：若 `exportBusy.Peek() != ""` 返回 false；否则置 `kind` 返回 true。
- `finishExport()`：置 `""`。
- `startHighlightExport()` / `startReplayExport(d)` / `startHighlightEventExport(id)`：先 `svc := st.Replay()` 与 `NewExportDir(kind)` 校验；`beginExport` 失败直接返回（不弹错）；成功后 `dest, err := st.NewExportDir(kind)`，失败走错误通知；在 goroutine 内用 `context.Background()` 调对应方法；完成后经 `st.Post`（desktop 包装 `ctx.Err()` 与 `win.Update`）回 UI 线程执行 `finishExport()` 与 `reportExport(kind, dest, err)`（成功时 `dir = dest`，与 `result.Directory` 相同）。`exportBusy` 只读写的信号只在 UI 线程改。
- 无取消 UI、不设超时；`replayMu` 在 Session 内再次互斥，返回 `live.ErrReplayBusy` 时通知“正在导出其他片段”，不重试。
- 通知统一 `st.notify(t ui.Toast)`（若 `st.toast == nil` 丢弃）。Toast ID 固定 `"replay-export"`，后一次结果替换前一次。

| 结果 | Toast 字段 |
| --- | --- |
| 高能成功（`kind=="highlight"`，`result.Directory` 或 `dest`） | `Title: "已导出高能片段"`，`Description: "成片目录与同名 ZIP 已保存"`，`Action: "打开目录"`，`Timeout: 6*time.Second`，`OnAction: st.openExportDir(dir)` |
| 普通回看成功（`kind=="replay"`，`dir = dest`） | `Title: "已导出最近 30 秒回看"`（按实际秒数），`Description/Action/Timeout` 同上 |
| `errors.Is(err, live.ErrNoHighlight)` 或 `ErrHighlightUnavailable`（仅高能导出） | `Title: "暂无可导出的高能片段"`，`Description: "最近 60 秒没有完整可用的已认证高能"`，`Action: "改存最近 30 秒"`，`Timeout: 6*time.Second`，`OnAction: func(){ st.startReplayExport(30*time.Second) }`。**绝不自动调用** |
| `errors.Is(err, live.ErrReplayBusy)` | `Title: "正在导出其他片段"`，`Timeout: 2*time.Second` |
| 其他错误 | `Type: "error"`，`Title: "导出失败"`，`Description: err.Error()`，`Timeout: 6*time.Second` |

`openExportDir(dir)`：`st.OpenPath == nil` 时用错误 Toast `"无法打开导出目录"`；否则调用，失败同样 Toast 显示 `err.Error()`。

#### 4.5.3 高能与回看弹层（`replay.go`）

在 `playbackDock` 第二组按钮（画中画之前）加：

```go
button(components.IconButtonOptions{
	Label: "高能与回看", Tooltip: "高能与回看 · F9", Icon: icons.Scissors,
	Disabled: func() bool { return disabled() || st.exportBusy.Get() != "" },
	Selected: func() bool { return st.ReplayOpen.Get() },
	OnClick:  func() { st.togglePopover(PopoverReplay) },
})
```

- 导出中保持 IconButton 的 `loading.Ring` 状态由按钮内的 `Disabled` 与旁边弹层里的 `loading.Ring(loading.Options{Size: 14, Color: …Accent.Foreground}).Label("正在导出…")` 表达；不另造图标切换动画（`IconButtonOptions.IconFunc` 只能返回 `*ui.SVG`，不能返回 loading 元素）。
- `ui.PopoverBase(replayBtn, st.ReplayOpen, func(panel ui.Element){ components.StagePopoverPanel(panel, store, width); … }, ui.Placement{Side: ui.SideTop, Align: s.Center, Offset: 10, EdgeMargin: 12})`。
- 宽度：`if compact() { return theme.DefaultLayout.StagePopoverCompact }`；否则 `StagePopoverWide`。
- 弹层挂载时（PopoverBase 只在打开时构造层）：创建 `events := ui.NewSignal[[]live.HighlightEvent](nil)`、`heard := ui.NewSignal(int64(0))`；立即取一次 `svc.Highlights()` 与 `svc.HeardSample()`；用 `c.After(time.Second, refresh)` 每秒刷新，`ui.OnCleanup` 取消定时器。关闭后不再有任何轮询或分配。
- 过滤：`ev.Exportable && !ev.Exported`，按 `Highlights()` 的原顺序取前 4 条。头部左侧 `Label("高能与回看", TextLabel, medium)`；右侧 `fmt.Sprintf("%d 条可导出", n)`，n 为 0 时 `"最近 60 秒"`，`TextCaption`、`tnum`。
- 行：`components.HighlightRow(store, HighlightRowOptions{Label: highlightKindLabel(ev.Kind), Evidence: highlightEvidenceLabel(ev.EvidenceTags), Age: highlightAge(heard, ev.PeakSample), Busy: func() bool { return st.exportBusy.Get() != "" }, OnExport: func() { st.startHighlightEventExport(ev.ID) }})`。
  - `highlightKindLabel`: `"climax" → "高能爆发"`，`"boomerang" → "毒奶反转"`，其他 → `"高能"`。
  - `highlightEvidenceLabel`: 按固定顺序 `off→官方高能`、`peers→多路共振`、`chat→弹幕共振`、`cue→解说高能`、`reversal→反转`，取前两项以 `" · "` 连接；未知 tag 忽略；空则 `"已认证高能"`。
  - `highlightAge`: `sec := max(0, (heard-peak)/48000)`，`fmt.Sprintf("%d 秒前", sec)`。
- 无可用条目：一行 `Label("暂未捕获高能，可导出最近片段", TextSmall, true)`。
- `components.HairlineH(store)` 后：`Label("快速回看", TextLabel, medium)` + 一行 `Label("普通回看，不带高能标记", TextCaption, true)`；三个等宽 `components.Button`（`SubtleButton`、`CompactButton`、`Round: true`、`Style(s.Grow(1), s.Basis(0))`）：`"15 秒"`、`"30 秒"`、`"60 秒"`，Tooltip `"导出最近 N 秒普通回看"`，`Disabled: busy`，`OnClick: st.startReplayExport(N*time.Second)`，点击后 `setPopover(PopoverNone)`。
- 打开弹层期间 `exportBusy` 变化时按钮禁用、行按钮禁用；`exportBusy` 变化导致弹层重绘，不进 `wake()` 的 idle 条件（弹层本身已阻止 idle）。

#### 4.5.4 快捷键与导播干预（`steering.go` + `stage.go`）

全部注册在 `stageView` 内（`stageView` 只在 `Page==Stage && nav.stage>=.9 && !FullScreen` 挂载，全屏或离开舞台时 `ui.Show` 自动清理 `Shortcut` 与 `Effect/Watch`）：

```go
ui.Shortcut(0, ui.KeyF9, func() {
	if c.ShortcutRepeated() || !st.stageShortcutAllowed(c) || st.phase() != phaseLive || !st.hasPicture.Peek() {
		return
	}
	st.startHighlightExport()
})
ui.Shortcut(0, ui.KeyN, func() {
	if c.ShortcutRepeated() || !st.stageSteerAllowed(c) {
		return
	}
	st.requestSkip(c)
})
ui.Watch(st.desiredTempFocus(c), func(next, prev string) { st.applyTempFocus(next) })
ui.OnCleanup(st.releaseTempFocus)
```

`ShortcutRepeated` 是 `*ui.Context` 的方法（`ui/inputmore.go`），用于丢弃按住产生的自动重复；`Context.After` 返回取消函数。

- `st.stageShortcutAllowed(c)`：沿用并追加 `!st.ReplayOpen.Peek()`；已含 `Page==Stage`、`!c.FocusTakesText()`、`guide<0`、`!accountsOpen`、`!versionOpen`、`!DelayOpen`、`!QualityOpen`。
- `st.stageSteerAllowed(c)`：`st.stageShortcutAllowed(c) && st.PreviewLive.Peek() && st.phase() == phaseLive && st.hasPicture.Peek() && st.sourceCount() >= 2 && !st.Monitor.Get().Direct && st.Monitor.Get().AppliedDelay > 0 && st.Replay() != nil`。`AppliedDelay/Direct` 来自每 250 ms 的 `ControlMonitor()`，诊断关也有值。
- `st.focusTargets()`：按 `st.Workspace.Peek().Casters` 顺序收集 `Enabled && !Muted && !IsOfficial && (URL != "" || SamplePath != "")` 的 ID，最多 4 个。若任一所选主播 `Pinned`，返回空（与后端一致；焦点键不抢持久化置顶）。`sortOrder` 只用于拖拽预览，不用于映射，避免拖拽中途编号跳动。
- `st.desiredTempFocus(c *ui.Context) func() string`（返回 `ui.Watch` 的 getter，内部用 `.Get()` 读取以建立依赖）：不在 `stageSteerAllowed(c)` 或存在 Pinned 时返回 `""`；否则 `for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}` 若 `c.KeyDown(key)` 且 `i < len(targets)` 返回 `targets[i]`；都没有返回 `""`。`c.KeyDown` 读取窗口级 `heldKeys` 响应式信号，窗口失焦（`SurfaceBlur`）即为空；`Workspace`、`KeysDown`、`PreviewLive`、`Status`（phase）变化都会重新求值，但只在返回值变化时回调。
- `st.applyTempFocus(next string)`：`next == prev` 不处理；若 `next == ""` 调 `st.releaseTempFocus()`；否则先释放旧租约，取 `svc := st.Replay()`，`lease := svc.SetTempFocus(next)`；`lease.Token == 0` 时不显示；否则保存 `st.focusLease = lease`、`st.TempFocus.Set(next)`、`st.sfxTick()`，并 `st.stopFocusCap = c.After(30*time.Second, func(){ st.releaseTempFocus() })`。
- `st.releaseTempFocus()`：停掉 cap（`stopFocusCap != nil` 调用并置 nil）；若 `st.focusLease.Token != 0` 且 `st.Replay() != nil` 调 `ReleaseTempFocus(st.focusLease)`；清 `focusLease`、`TempFocus.Set("")`。幂等。
- 退出舞台/全屏挂载切换：`ui.OnCleanup(st.releaseTempFocus)`（stageView 卸载时执行）；`setPage` 离开 Stage 也调一次。
- `st.requestSkip(c)`：`svc := st.Replay()` 为空返回；`ack := svc.RequestSkipCurrent()`；`ack.Accepted` 时 `st.SteerHint.Set("句末换人")`、`st.sfxTick()`，并在 `c.After(2500*time.Millisecond, …)` 中仅当仍为同一文案时清空；`ui.Watch(st.PlayingSource.Get, …)` 在源变化时清空 `SteerHint`；拒绝时 `st.notify(ui.Toast{ID:"steer-skip", Title: ack.Reason, Timeout: 1800*time.Millisecond})`（`ack.Reason==""` 时用 `"当前无法跳过"`），不放音效。
- 顶部提示复用现有 `topBar` 的 `components.StagePill`：在在播胶囊之后各加一个 `ui.Show`，`SteerHint != ""` 显示 `StagePill(st.StageTheme, "切换提示", "", nil, func(){ Label(SteerHint, TextSmall, false) })`；`TempFocus != ""` 显示 `"聚焦 · " + sourceName(st, id)` 且导播舱展开时该主播卡片 `OnAirBar` 的 `active` 追加 `|| st.TempFocus.Get() == id`。两者在全屏不显示（`stageView` 本就不在全屏挂载）。
- `Tab` 不做任何绑定：`ui.Shortcut` 不注册 `KeyTab`，焦点遍历与 `PopoverBase` 内 Tab 行为保持原样（加回归测试）。

#### 4.5.5 诊断时间轨（`program_monitor.go`）

- 悬停标签：`sourceName(st, v.Source) + " · " + reasonLabel(v.DirectorReason) + " · " + 前 18 个 rune 文本`；`v.DirectorReason == ""` 时省略原因段。`reasonLabel` 映射：`pinned→固定主播`、`mpc-boomerang→反转高能`、`mpc-contrast→观点对照`、`mpc-complementary→战术互补`、`mpc-climax→高能节点`、`mpc-fairness→均衡轮换`、`mpc-relay→普通接力`、`user-skip→人工跳过`、`user-focus→临时聚焦`、`start→开始`、`delay→切档`、`bridge→故障桥接`、`media-gap→缺料补接`、`mode→模式切换`、`retime→时钟修正`、`rendition→换画质`；未知原样显示。
- 高能刻度：读取 `st.Monitor.Get().Marks`；仅绘制 `PeakMS >= m.NowMS-pastMS && PeakMS <= m.NowMS` 的刻度，按时间轴映射 `x = (PeakMS-start)*scale`，在已播区域顶部画一枚 4×4 旋转 45° 的菱形（`Draw` 中用 `p.Fill` 的四点或小方块旋转方式按 MyGo `Painter` 已有 API 实现；颜色：`climax` 用 `p.Status.Warning.Foreground`，`boomerang` 用 `p.Accent.Foreground`，`Exported` 降为 0.45 透明度）。不新增动画帧，折叠 8px 不画菱形，展开 28px 才画与命中。
- 点击：轨道 `OnPointer` 在 `PointerPress`（左键、按钮 0）时把 x 映射回 `ms`，若落在任一刻度 ±6 像素内且 `!ev.Exported && ev.Exportable`，调 `st.startHighlightEventExport(mark.ID)` 并关闭刻度处理；不处理拖动。悬停标签同步显示刻度：`"高能刻度 · <kindLabel> · <tagsLabel>"`。
- 原因与刻度数据全部来自 `Monitor()`，诊断关闭时 `programTrack` 不挂载（现有 `ui.Show(st.diagnostics && phaseLive && !compact)`），`ControlMonitor()` 不读 `Marks`。
- 圆角：展开态内段圆角用 `m.Concentric(m.InnerRadius, m.Space(theme.Space04))`。

#### 4.5.6 Specimen 实验室与门禁

`specimen.go` 追加一张卡（现有卡片之后，保持 `ElevatedCard` + `SectionHeader` 风格）：

- `SectionHeader(st.Theme, "设计系统校准", "Concentric / HighlightRow / StagePopoverPanel / Toast Action")`；
- 三级同心圆角样例：外 `PanelRadius`、内 `Concentric(PanelRadius, Space12)`、按钮 `ButtonRadius(InlineHeight)`，每个标注数值；
- 两个 `components.HighlightRow` 样例（一枚 `"高能爆发"` + `"官方高能 · 弹幕共振"` + `"12 秒前"`，一枚 `"毒奶反转"` + `"多路共振 · 反转"` + `"34 秒前"`），`OnExport` 只弹 `st.notify(ui.Toast{Title:"示例：导出该条高能", Timeout: 2*time.Second})`；
- 一个静态 `StagePopoverPanel` 包裹的示例（`ui.Box()` 作为 panel，宽 `func() float32 { return theme.DefaultLayout.StagePopoverWide }`），内部放一行说明文字与 `HairlineH`；
- 一个“演示带动作通知”按钮，触发 `c.AddToast(ui.Toast{ID:"specimen-action", Title:"示例通知", Description:"Action 按钮由 MyGo Toast 提供", Action:"知道了", Timeout: 6*time.Second})`。

`internal/ui/shell/design_test.go` 追加：

- `TestDesignBoundaries` 增加正则：非 `state.go` 的 `shell/*.go` 禁止 `DelayOpen.Set(`、`QualityOpen.Set(`、`ReplayOpen.Set(`；禁止 `shell/*.go` 非测试源码出现 `s.Padding([0-9]`、`s.Gap([0-9]` 仅在**新文件** `replay.go`、`steering.go` 中检查（旧文件保持现状，避免误伤）；保留既有全部禁令。
- `TestNoInlineSVGOutsideIcons`：扫描 `internal/ui/shell/*.go` 与 `internal/ui/components/*.go` 非测试文件，命中 `<svg` 或 `MustParseSVG` 失败。
- `TestSpecimenIncludesDesignCalibration`：读取 `specimen.go` 源码含 `HighlightRow(`、`StagePopoverPanel(`、`Concentric(` 调用（防实验室漏项）。

#### 4.5.7 必测（Go 测试名可按实现微调，行为不可少）

| 测试 | 可判定条件 |
| --- | --- |
| `TestStagePopoverSingle` | `togglePopover` 三个枚举两两切换始终至多一个 bool 为真；`setPage(Home)`、`fullscreen(true)`、`setDock(true)`、源数降到 1 后 `popover()==PopoverNone`；弹层打开时 `wake()` 不安排 idle；Esc 关闭后恢复；`stageShortcutAllowed` 在 Replay 打开时为 false |
| `TestReplayExportF9` | 用 fake `ReplayService`：F9 调 `ExportLatestHighlight`；成功 Toast 有 `Action=="打开目录"`，点击调 `OpenPath(result.Directory)`；`ErrNoHighlight` 与 `ErrHighlightUnavailable` 分别提示且 `Action=="改存最近 30 秒"`，未点击前不调用 `ExportReplay`，点击后以 30s 调用一次；`exportBusy` 期间再次触发不重复调用；其他错误为 `"error"` Toast 且不显示已导出 |
| `TestReplayPopoverRows` | 打开弹层创建 `Highlights()` 轮询；只显示 `Exportable && !Exported` 前 4 条；`climax/boomerang/证据/年龄` 文案正确；空列表显示 `"暂未捕获高能，可导出最近片段"`；点击行“导出”以该条 `ID` 调 `ExportHighlight`，成功后行消失；关闭弹层后 `Advance(3s)` 不再调用 `Highlights()`/`HeardSample()` |
| `TestReplayQuickButtons` | 三个按钮分别以 15s/30s/60s 调 `ExportReplay`，点击后关闭弹层；导出中按钮禁用 |
| `TestStageSteerSkipKey` | 舞台实时多路态按 `N` 调 `RequestSkipCurrent` 恰好一次，重复键 `Key` 与 `KeyPress`+`KeyRepeat` 不二次触发；受理显示 `"句末换人"` 并在源变化或 2.5s 后消失；拒绝时 Toast 显示 `ack.Reason`；弹层打开/文本聚焦/非实时/直看态按 `N` 不调用 |
| `TestStageSteerHoldFocus` | `KeyPress(0, Key1..Key4)` 分别以 `focusTargets()` 顺序调 `SetTempFocus(id)`，`KeyRelease` 调 `ReleaseTempFocus(同一 lease)`；按 2 换到另一个主播时先释放旧租约再设新租约；`tt.SetFocused(false)` 后自动释放且 `TempFocus==""`；`tt.Advance(30*time.Second)` 到期释放；切到 Home / 进入全屏 / 打开弹层 / 文本聚焦 / 任一 Pinned / 非实时 / 只有官方+1 路时释放或不触发；`focusTargets` 不含官方、静音、禁用主播 |
| `TestStageSteerNoTabCapture` | 舞台实时多路态时 `tt.Key(0, ui.Tab)` 不调用 `RequestSkipCurrent`，焦点按 MyGo 遍历移动（与未改动前对照），PopoverBase 打开时 Tab 仍进入面板 |
| `TestProgramTrackReasonAndMarks` | 诊断开启、`Monitor` 带 `Marks` 时悬停车段出现中文原因；`Marks` 在 20 秒窗内绘制并可点击，点击调用 `ExportHighlight(id)`；`Exported` 条目不可点击；诊断关闭时不构造 track、不改 `Monitor` |
| `TestStageResponsive` | 640×500、1280×800、`UIFontSize=12/14/20`、导播舱开合组合下：新按钮、回看弹层标题、三枚运行时长按钮、空态文案均可见且 `tt.Find` 的矩形落在窗口内、互不重叠；紧凑态弹层宽度为 224 |
| `TestControlMonitorUnchanged` | `ControlMonitor()` 返回字段与原语义一致（`Direct/AppliedDelay`），`Marks==nil`；`Monitor()` 的 `Marks` 与 `Highlights()` 一致；`sameMonitor` 在仅 `Marks` 不同时返回 false |

### 4.6 `cmd/intercut/desktop.go`

- `runDesktop` 中 `window.Open(... Configure: func(st *shell.State){ … })` 内追加注入：

```go
st.Replay = func() shell.ReplayService {
	if session == nil {
		return nil
	}
	return session
}
st.Post = func(fn func()) {
	win.Update(func() {
		if ctx.Err() == nil {
			fn()
		}
	})
}
st.NewExportDir = newDesktopExportDir
st.OpenPath = func(path string) error { return mygo.Shell.OpenPath(path) }
```

- `session` 变量仍只在 UI 线程（`win.Update` 回调）赋值，只有 `st.Replay()` 在 UI 线程读取；导出 goroutine 只持有已取出的接口值，不再访问 `session` 变量。`session` 关闭（`cancel` / 新 `live.New` 仅发生一次）后旧导出由 Session 自己的 `ctx` 错误路径处理，不必额外取消。
- 新增文件 `cmd/intercut/desktop_export.go`：

```go
// desktopExportRoot returns %USERPROFILE%\Videos\Intercut (os.UserHomeDir).
func desktopExportRoot() (string, error)

// newDesktopExportDir(kind) creates a fresh directory path under the root:
// intercut-<kind>-YYYYMMDD-HHMMSS, suffix -2..-99 when the directory or its
// ".zip" already exists. The root is created with os.MkdirAll(0o755).
func newDesktopExportDir(kind string) (string, error)

// newExportDirAt is the testable core with explicit root and clock.
func newExportDirAt(root, kind string, now time.Time) (string, error)
```

  命名只允许 `kind ∈ {"highlight","replay"}`，其他返回错误；目录本身由 `media.WriteReplay` 创建（它要求目标不存在），本函数只算路径并 `MkdirAll` 根。不用 `exec` 启动资源管理器。
- `desktop.go` 现有 `presentDesktop` 等逻辑不改；`fi` 无新增导入 `live` 已有。
- 测试 `cmd/intercut/desktop_export_test.go`：`TestNewExportDirAt` 固定时钟验证名称、根目录自动创建、已存在目录或 `.zip` 时递增后缀、非法 kind 报错。
- 不把导出路径写进 workspace 配置；不改 `config` 包。

---

## 5. Pi DS 组并行工作包

A/B 可立即并行；C 依赖 A、B 的签名（先用接口与 fake 编写测试，等 A/B 合并后跑真实现）；D 在 C 合并后接字段与注入。每个包只改“拥有文件”，其他一律只读。

### 包 A：设计基座

- 拥有：`internal/ui/theme/metrics.go`、`internal/ui/theme/theme_test.go`、`internal/ui/components/stage_replay.go`（新）、`internal/ui/components/design_test.go`、其余 `internal/ui/components/*` 只允许新增文件不改现有组件。`internal/ui/icons/*` 不改。
- 交付：3 个 `LayoutMetrics` token；`Concentric` 文档与矩阵测试；`StagePopoverPanel`、`HighlightRowOptions`/`HighlightRow`；组件级 Tester 测试与 `tt.Untracked()` 空断言；`go test ./internal/ui/theme ./internal/ui/components` 全绿；`gofmt`。
- 禁止：改 `shell`、`live`、`cmd`、`go.mod`/`go.sum`、现有组件签名、图标。

### 包 B：导播后端

- 拥有：`internal/live/session.go`、`internal/live/program.go`、`internal/live/steer.go`（新，含 `skipPath` 与 `syncSteering`）、`internal/live/steer_test.go`（新）、`internal/live/highlights.go`、`internal/live/monitor.go`、`internal/live/replay.go`、`internal/live/replay_export.go`、相关既有 live 测试（只追加）。
- 交付：`SkipAck/FocusLease`、`RequestSkipCurrent/SetTempFocus/ReleaseTempFocus`、`syncSteering`、`skipPath`、原因常量与 `markerReason` 白名单、`ErrReplayBusy` 导出、`ExportHighlight`（抽取 `exportHighlightLocked`）、`ProgramMark`/`Monitor.Marks`/`sameMonitor`、`HeardSample`。
- 必过测试（新增）：`TestSteerSkipUsesEarliestLegalTurn`（两合法 turn 取最早 `videoAt`，`reason=="user-skip"`、`mode=="mpc"`、`mask==EvidenceNone`；无合法 turn 不设 `next`）、`TestSteerSkipKeepsDwellAndSeam`（刚切完驻留内请求不在驻留前切；双侧无静默缝不切）、`TestSteerSkipExpiryResetAndCommit`（8 秒到期、`resetOutput` 丢弃旧请求、切一次即消费）、`TestSteerFocusRuntimePinned`（仅本次求解置 `Pinned`，`ReasonUserFocus`；释放恢复；配置 Pinned 优先；目标不在 `byID` 不切；`roster` 不变；驻留与 `relaySeam` 仍生效）、`TestSteerConcurrentSafety`（并发请求 + 节目循环，`-count=20` 无数据竞争与 panic）、`TestExportHighlightSpecific`（按 ID 成功并标 exported；不存在/已导出/不可用/窗外跨 `ErrHighlightUnavailable`；忙为 `ErrReplayBusy`；不回落其他候选；失败不产目录/ZIP）、`TestMonitorMarksAndSameMonitor`、`TestControlMonitorZeroAlloc`（`testing.AllocsPerRun` 为 0）、`TestMarkerReasonSteer`。
- 回归全过：`go test -count=1 ./internal/live ./internal/director ./internal/media ./cmd/intercut-review`（含 `TestFault|TestTier|TestRetime|TestRapidCut|TestReturnCooldown|TestRelaySeam|TestDriftingStereo|TestComputeRenderedAudioSeams`）。
- 禁止：改 `internal/director`、`internal/media`、`go.mod`/`go.sum`、放宽 `policy.go` 数值、改任何既有测试期望。

### 包 C：舞台外壳

- 拥有：`internal/ui/shell/state.go`、`stage.go`、`shell.go`、`program_monitor.go`、`sources.go`、`dock.go`、`specimen.go`、`design_test.go`；新文件 `replay.go`、`steering.go`、`replay_test.go`、`steering_test.go`；其余 `shell/*_test.go` 仅在断言随状态机变更多余时按需调整（不改已有行为断言）。
- 交付：4.5 全部状态字段、控制器、`ReplayService`、导出流程与通知、回看弹层、`F9`/`N`/`1–4`、诊断轨升级、Specimen 卡、AST 门禁与 4.5.7 测试。
- 测试可用 fake `ReplayService` 注入 `st.Replay`，`st.Post = func(fn func()){ fn() }`，`st.NewExportDir`、`st.OpenPath` 用闭包记录；测试结束断言 `tt.Untracked()` 对新 flow 不产生新增未跟踪读（可在测试开始前记录基线长度比较，或仅子组件测试严格为空）。
- 禁止：改 `theme`/`components`/`icons`/`live`/`cmd`、新增 `ui.Shortcut` 绑定 `KeyTab`、在 `shell` 直接写颜色/圆角/字号数字、改 `ToastCard`/`NoticePanel`、改既有 `TestDesignBoundaries` 的原有规则。

### 包 D：桌面绑定、文档与集成

- 拥有：`cmd/intercut/desktop.go`、`cmd/intercut/desktop_export.go`（新）、`cmd/intercut/desktop_export_test.go`（新）、`docs/usage.md`、`docs/development.md`（只追加本轮快捷键/导出目录说明）、`docs/ui-director-upgrade.md` 之外不改其他 docs。
- 交付：`st.Replay/Post/NewExportDir/OpenPath` 注入；`desktopExportRoot/newDesktopExportDir/newExportDirAt`；`TestNewExportDirAt`；`go build ./...`、`go test ./cmd/intercut/...`；在 `docs/usage.md` 写 `N`、`1–4`、`F9` 与导出目录约定。
- 禁止：改 `live`、`shell`、`theme`、`components`、`icons`、`go.mod`/`go.sum`、`internal/config`、打包/发布脚本；不引入 `os/exec` 打开目录。

---

## 6. Neon High 独立验收标准

验收在合并 A→B→C→D 后的工作区进行，基线提交与依赖文件核对：

```sh
export CGO_ENABLED=0 GOWORK=off
git diff --exit-code HEAD -- go.mod go.sum
bash scripts/check.sh
gofmt -l cmd internal scripts/pip-eval scripts/relay-corpus   # 必须为空
```

### 6.1 静态与单测门禁（全部通过方可进入实机）

1. 全量 `bash scripts/check.sh` 通过；`go test -count=1 ./...` 通过。
2. `go test -count=1 ./internal/ui/theme ./internal/ui/components ./internal/ui/shell ./internal/live ./internal/media ./cmd/intercut ./cmd/intercut-review ./internal/director` 通过。
3. 故障与接缝回归：`go test -count=1 -v -run 'TestFault|TestTier|TestRetime|TestRapidCut|TestReturnCooldown|TestReset|TestRelaySeam|TestDriftingStereo|TestComputeRenderedAudioSeams' ./internal/live ./internal/media` 全绿；`TestSteer*`、`TestExportHighlightSpecific`、`TestMonitorMarksAndSameMonitor`、`TestControlMonitorZeroAlloc`、`TestStagePopoverSingle`、`TestReplayExportF9`、`TestReplayPopoverRows`、`TestStageSteer*`、`TestStageSteerNoTabCapture`、`TestProgramTrackReasonAndMarks`、`TestStageResponsive` 全绿。
4. AST 门禁：`TestDesignBoundaries`（原有 + 信号写点 + 新文件数字间距）、`TestNoInlineSVGOutsideIcons`、`TestIconsValidAndNoPencil`、`TestSpecimenIncludesDesignCalibration` 通过。
5. 代码审查确认：`tab`/`KeyTab` 未新增绑定；无 `exec.Command("explorer`、`os/exec` 打开目录；无新增模型/网络；无改 `internal/director`、`internal/media`、`policy.go` 常量；`ControlMonitor` 函数体未变；`ExportReplay`/`ExportReplayRange`/`ExportLatestHighlight`/`ExportHighlight` 的入口都经 `replayMu.TryLock`。

### 6.2 UI 与交互验收（Tester + 实机截图/目视）

- **弹层互斥**：Delay/Quality/Replay 任意切换时只有一个打开；Esc 逐层关闭（先文本、再弹层、再叠加层）；离开 Stage、进全屏、展开导播舱、源数降到 1 自动关闭；弹层打开期间控制坞不被 idle 隐藏。
- **F9 闭环**：成功导出 Toast 带“打开目录”，点击后系统文件管理器定位到导出目录；无高能时 Toast 带“改存最近 30 秒”且点击前无普通回看发生；导出中按钮与行按钮禁用、F9 不重复触发；`%USERPROFILE%\Videos\Intercut\intercut-highlight-…` 与 `intercut-replay-…` 同时存在目录与同名 ZIP；同名冲突自动追加 `-2`。
- **导播干预**：`N` 只在舞台非全屏、实时多路延迟态生效；受理后顶部出现“句末换人”，源切换或 2.5 秒后消失；按住 `1–4` 顶部显示“聚焦 · 主播名”，松开即消失并归还 MPC；Alt+Tab 切到别的窗口后回来不残留聚焦；按 Tab 仍按 MyGo 焦点顺序遍历（不被拦截），Popover 打开时 Tab 仍进入面板。
- **诊断轨**：仅开启“显示技术图表”且非紧凑舞台显示；悬停段显示中文原因；近 20 秒高能刻度可见、可点击导出该条（已导出不可点）；关闭诊断后无轨迹、无额外高能查询（`ControlMonitor` 零分配）。
- **响应式**：640×500、1280×800、`UIFontSize=12/14/20`、导播舱开/合：新按钮、弹层、Toast 不裁切、不溢出、不重叠。全屏下 F9/N/1–4 无反应、无 Toast、无顶部提示。
- **Specimen**：设置页进入设计实验室看到同心圆角样例、两枚 `HighlightRow`、`StagePopoverPanel` 示例、带动作按钮的 Toast；视觉与 Starfield 暖曜石 + Liquid Glass 一致，无新增图标/铅笔/Emoji。
- 用 `grep -rn "pencil\|pen" internal/ui` 与源码审查确认零新图标、零 Emoji。

### 6.3 `BV1Z81QBXESa` 年总决赛实测清单

素材：B 站 `https://www.bilibili.com/video/BV1Z81QBXESa`（2025 KPL 年总决赛，199P 多二路合集）。Neon 初稿列出的 `p=8/40/102/108/125` 为待核对值：下载前必须按页面标题与时长确认它们属于同一局（Neon 称第 2 局），对不上就重新挑选同局 4–5 路二路；把最终分P、标题、时长、本地文件路径写入验收记录。素材放本地不入库；应用不负责下载，验证只用本地文件或既有回环夹具。

步骤与通过条件：

1. **准备配置**：写临时 `configs/kpl.bv-…json`（不入库或明确标记本地临时），各路指向下载转成的本地样本；同一局、时间轴对齐；可选官方官方源标注 `is_official` 做对照，另一轮跑无官方。
2. **离线排片**：`CGO_ENABLED=0 go run ./cmd/intercut-offline -config <cfg> -out-dir <new> -render=false`；再跑 `-scheduler greedy`。通过：命令退出码 0；`edl.json` 审计 `midCutIns == 0 && midCutOuts == 0 && fadeOverlaps == 0`；`highlights` 仅含最终 EDL 完整覆盖的语句；两次同参数（去时间戳）输出结构一致；MPC 与 greedy 的 `mpc_stats` 各自符合既有规则（greedy 为 `nil`）。
3. **离线结果人工抽查**：逐条核对检出的 `contrast/complementary/boomerang/climax`：每条给出支持/反驳与所属时间；若发现规则误判或真实闭集漏检，只能加纯 Go 规则与回归负例/正例后重跑全部既有单测；没有真值时在报告写“样本不足”，不得宣称准确率。
4. **实时静音回环**：用同局 4–5 路构造 260 秒以上本地样本，`go run ./cmd/intercut -config <cfg> -replay -silent -trace <new.jsonl>`（或 `scripts/replay.sh -silent` 对既有样本），随后 `cmd/intercut-review -trace <trace> -strict`。通过：`strict` 失败列表为空（`fails` 长度 0）；缺料、未审计常规切点、切入打断、切出打断、淡化重叠、日志丢失均为 0；时间轴误差 P95 ≤ 1000/30 ms；节目响度 [-15,-13] LUFS、真峰值 ≤ −1 dBTP、呈现帧 >100、心跳最大间隔在 (0,1800) ms（与既有回环脚本门禁一致）。实时运行中结束一轮时，trace 中 `cut` 事件若带 `director_reason=user-skip` 或 `user-focus`，其 `reason` 仍为 `"mpc"`、`evidence_tags` 为空数组；`intercut-review` 的 `cut_reasons`/`heard_cut_reasons` 能计入这两个新原因。`user-skip`/`user-focus` 的确定性验证由 6.1 的 `TestSteer*` 承担，真实素材只做观察记录；没有触发也不判失败。
5. **命令行高能/回看导出**：`go run ./cmd/intercut -config <cfg> -replay -silent -export-highlight <new> -clip-at <触发点>` 以及普通 `-export-replay <new> -clip-length 20s -clip-at <点>`。通过：
   - 有认证高能：生成目录 + 同名 ZIP，逐文件内容一致；`timeline.json` 含 `export_meta.mode=="highlight"`，所有 marker 的 `in/out` 落在一帧范围内；`premiere.xml` 可解析且 marker 合法；`ffprobe` 帧数等于 `timeline.frames`；WAV 采样帧数等于 `span`；无任何 `staging` 路径；
   - 无认证高能：命令返回非零，`ErrNoHighlight`/`ErrHighlightUnavailable` 在日志明确，目录与 ZIP 均不存在；
   - 普通回看目录/ZIP 无 `export_meta`、无 marker。
6. **桌面实机**：按[启动与诊断](../scripts/launch-intercut.md)先在 daemon 方式启动构建的 `Intercut.exe`，再 `python -X utf8 scripts/launch-intercut.py --exe <exe>` 验证 `visible=1 minimized=0 foreground=1`。用同局样本（本地 `sample_path` 或回放配置）进入舞台，静音运行：
   - 按 F9 或点“高能与回看”导出最近高能：观察进度、Toast 与“打开目录”打开 `%USERPROFILE%\Videos\Intercut\intercut-highlight-…`；
   - 无高能时按 F9 必须出现“改存最近 30 秒”而非偷偷导出普通回看；
   - 按 `N` 请求跳过：句末出现“句末换人”，随后在合法句末换到另一位主播，整句不被切断（回放 trace 与 review 校验 `midCutIns/midCutOuts==0`）；
   - 按住 `1–4` 聚焦对应非官方主播，松开或 Alt+Tab 失焦后归还；全屏 F11 下按 F9/N/1–4 无任何变化、无 Toast；
   - 打开“显示技术图表”，观察时间轨悬停原因与高能刻度，点击刻度导出该条高能；关闭诊断后界面无刻度且无额外负载；
   - 设置页进入设计实验室检查新增卡片。
7. **性能/回归**：`TestControlMonitorZeroAlloc`、`TestSteerConcurrentSafety -count=20` 通过；`go test -count=1 -run '^TestRecordedRelay$' ./internal/live` 在 `INTERCUT_RUN_SAMPLES=1` 且本地旧缓存存在时切镜数与基线偏差 ≤15%、各路时长差 ≤5 个百分点（与 `docs/director-upgrade.md` 的录播对照相同门槛）；旧五路静音回环 `bash scripts/replay.sh -silent` 仍全部门禁通过。

### 6.4 明确不在此轮验收

中英切换、浅色主题、连续圆角、手机端、四平台同场直播、真实有声 WASAPI 回环、真实 Premiere/剪映导入、整场录制或分轨重建、新模型或网络弹幕。以上单列，不得在验收报告中写成已通过。

---

## 7. 风险与回退

- `skipPath` 与所有既有 `firstRelay` 条件完全同源；若实机发现跳过响应慢（原因：目标 turn 被驻留或缺清尾拖到 8 秒外），只调整 `steerSkipWindow` 或 UI 提示文案，不放宽门禁。
- 临时聚焦沿用既有 Pinned 的 `handoff`，可能在短停顿处生效；这是 MyGo/Intercut 既有置顶行为的延续，不承诺“只在句末”。若实测体验不佳，回退为 UI 隐藏 `1–4` 绑定即可，后端代码可保留不调用。
- 回看弹层每秒一次 `Highlights()` 仅在弹层打开时发生；若诊断开启同时弹层打开的分配仍可接受，不新增缓存层。
- 若 `mygo.Shell.OpenPath` 在目标机无响应或失败，Toast 显示系统错误；不改用 `exec` 兜底。
- 任何回归先定位新增触发信号；不得通过削弱切点保护、审计门槛、`-strict` 条件或更换样本过关。
