# Intercut 桌面设计系统、导播干预与高能导出验收记录（Neon High）

2026-12-24，Windows 11 本机，`CGO_ENABLED=0`、`GOWORK=off`。方案定稿见 [ui-director-upgrade.md](ui-director-upgrade.md)，操作说明见 [usage.md](usage.md)。

## 1. 本轮交付范围

- **设计基座（包 A）**：`internal/ui/theme/metrics.go` 追加 `StagePopoverCompact`（224）/ `StagePopoverNarrow`（304）/ `StagePopoverWide`（360）；新增 `internal/ui/components/stage_replay.go`（`StagePopoverPanel`、`HighlightRow`），遵守 4px 网格与 `Concentric` 同心圆角，零 `internal/live` 依赖，零新增图标。
- **导播后端（包 B）**：新增 `RequestSkipCurrent`、`SetTempFocus`、`ReleaseTempFocus`、`HeardSample`、`ExportHighlight(ctx, id, dir)`、导出 `ErrReplayBusy`、`ProgramMonitor.Marks`、`ReasonUserSkip` / `ReasonUserFocus` 与 `markerReason` 白名单；跳过严格走 `firstRelay` + `relaySeam` + `splice`，零放宽驻留与回切冷却；`ControlMonitor()` 保持原函数体与零分配。
- **舞台外壳（包 C）**：`StagePopover` 单一弹层控制器收口延迟/清晰度/高能回看三弹层互斥；新增控制坞「高能与回看」按钮（`icons.Scissors`）、回看弹层、F9 高能导出 + MyGo `ui.Toast` 动作回执（无高能提供「改存最近 30 秒」按钮，不静默顶替）；新增 `N` 句末跳过与 `1–4` 窗口级 `Context.KeysDown()` 按住聚焦（不绑定 `Tab`）；诊断时间轨支持中文原因悬停与近 20 秒高能刻度点击导出；`specimen.go` 新增设计系统校准卡。
- **桌面绑定与文档（包 D）**：`cmd/intercut/desktop.go` 注入 `Replay/Post/NewExportDir/OpenPath`（使用 `mygo.Shell.OpenPath`，无 `os/exec`）；`cmd/intercut/desktop_export.go` 输出至 `%USERPROFILE%\Videos\Intercut\intercut-<kind>-YYYYMMDD-HHMMSS` 并处理目录/ZIP 冲突后缀 `-2..-99`。
- **验收期微调**：在 `internal/live/direct.go` 的 `dropLookahead()` 补齐 `p.skip = nil`；在 `internal/ui/shell/steering.go` 为 `requestSkip` 补 `cancelSteerHint` 防连按 `N` 提前清空「句末换人」。

## 2. 静态门禁、单测与回归

- 依赖与格式：`git diff --exit-code HEAD -- go.mod go.sum` 退出码 `0`；`gofmt -l cmd internal scripts/pip-eval scripts/relay-corpus` 为空；无新增 `KeyTab` 绑定、无 `explorer.exe` 调用、无铅笔图标与 Emoji、无内联 SVG。
- 全量检查：`bash scripts/check.sh` 全部 19 个包通过。
- 故障与接缝回归：`TestFaultMatrix`、`TestFaultRejoin`、`TestFaultNoSafeCandidate`、`TestDriftingStereoAcrossSeams`、`TestRetimeMustNotSkipSpeech`、`TestRapidCutRetention`、`TestReturnCooldown`、`TestTierBufferDelayRechecksBothClocks`、`TestReset*`、`TestRelaySeamNativeIntervals`、`TestComputeRenderedAudioSeams_*` 全绿。
- 本轮新增定向测试全绿：
  - 设计基座：`TestConcentricRadiusMatrix`、`TestStagePopoverAndHighlightRow`（12/14/20 字号无 `Untracked`）。
  - 导播后端：`TestSteerSkipUsesEarliestLegalTurn`、`TestSteerSkipKeepsDwellAndSeam`、`TestSteerSkipExpiryResetAndCommit`、`TestSteerFocusRuntimePinned`、`TestSteerConcurrentSafety`（`-count=20` 通过）、`TestExportHighlightSpecific`、`TestMonitorMarksAndSameMonitor`、`TestControlMonitorZeroAlloc`（`0 allocs/op`）、`TestMarkerReasonSteer`。
  - 舞台外壳与桌面：`TestStagePopoverSingle`、`TestReplayExportF9`、`TestReplayPopoverRows`、`TestReplayQuickButtons`、`TestStageSteerSkipKey`、`TestStageSteerHoldFocus`、`TestStageSteerNoTabCapture`、`TestProgramTrackReasonAndMarks`、`TestStageResponsive`（640×500 / 1280×800 × 字号 12/14/20 × 导播舱开合 12 组全绿）、`TestControlMonitorUnchanged`、`TestDesignBoundaries`、`TestNoInlineSVGOutsideIcons`、`TestIconsValidAndNoPencil`、`TestSpecimenIncludesDesignCalibration`、`TestNewExportDirAt`。

## 3. `BV1Z81QBXESa` 2025 KPL 年总决赛真题实测

- **测试素材**：B 站 `https://www.bilibili.com/video/BV1Z81QBXESa`（2025-11-08 成都 AG 超玩会 vs 重庆狼队，199P 多二路合集），核对分 P 与时长后选取第 2 局中后期决胜段（原视频 `20:00–31:00`）4 路高反差二路：
  - `p=8` Cat 2（`tmp/ui-upgrade-20261224/bv-samples-late/cat_g2.mp4`，660 s）
  - `p=40` MrGemini 2（`tmp/ui-upgrade-20261224/bv-samples-late/mrgemini_g2.mp4`，660 s）
  - `p=108` 吕德华 2（`tmp/ui-upgrade-20261224/bv-samples-late/lvdehua_g2.mp4`，660 s）
  - `p=125` 树叶 2（`tmp/ui-upgrade-20261224/bv-samples-late/shuye_g2.mp4`，590 s）
- **跨赛季顶栏时钟实测发现**：2025 KPL 年度总决赛顶栏 HUD 将时钟放在最顶端（`y ≈ 0.0125`，宽扁斜体数字），而默认 `KPLDefaultClockROI`（`y = 0.045`）在 2025 画面对应的是人头比分，因此纯视觉时钟模板读数为 0。
- **纯 Go GCC-PHAT 音频指纹对齐验证**：使用内置 `align.EstimateAudioLagCoarseToFine` 跨越最大 82 秒延迟差精准对齐（相对 Cat：MrGemini `+81968 ms` PSR 10.69、吕德华 `+68987 ms` PSR 8.10、树叶 `+4242 ms` PSR 7.16），获得 **574 秒**（`00:02 .. 09:36`）公共重叠窗口；在 `timeline=300s` 抽帧人工核验，4 路全部精确锁死在赛内 `12:19` 暗影主宰团战同一帧。
- **离线全链路排片（无官方参考流对照）**：
  - `cmd/intercut-offline -scheduler greedy -render=false`：5 刀，Cat / 吕德华 / 树叶 / MrGemini 4 路全出镜，审计 `midCutIns=0, midCutOuts=0, fadeOverlaps=0`，重复运行去时间戳后 `edl.json` 逐字节一致（`DETERMINISTIC_EQ=True`）。
  - `cmd/intercut-offline -scheduler mpc -render=false`：40 次求解平均 `0.03 ms`，因无官方参考流做 PBFDAF 消噪，各路 VAD 合并为 19–29 条超长语段，4 刀中出现 `midCutOuts=2, fadeOverlaps=2`；`highlights=0`，未在缺少独立官方证据时虚报高能或反转。

## 4. 既有语料与 260 秒五路静音回环回归

- **773 秒基线录播（`INTERCUT_RUN_SAMPLES=1 TestRecordedRelay`）**：12 / 30 / 60 秒三档切镜数（45 / 62 / 65）、单句数（16 / 33 / 39）与四路出镜时长与改动前基线逐位一致，零退化。
- **260 秒五路含官方流静音回环（`bash scripts/replay.sh -silent` + `-strict`）**：
  - 报告文件：`data/output/replay/replay-silent.review.json`，`failures: []`（全部严格门禁通过）。
  - 实测指标：已听 `253.11 s`、呈现 `7580` 帧、识别 `154` 句、切档 `60 → 30 → 12 → 60 s`、断流与内容跳变均恢复；时间轴误差 P95 **`14.74 ms`**、最大统计间隔 `1011 ms`、响度 **`-13.73 LUFS`**、真峰值 **`-1.05 dBTP`**；缺料、`midCutIns`、`midCutOuts`、`fadeOverlaps`、未审计常规切点、识别丢弃、日志丢失均为 **`0`**。

## 5. 桌面构建与实机启动

- 构建产物：`tmp/ui-upgrade-20261224/bin/Intercut.exe`（`34.18 MB`，`CGO_ENABLED=0`，`-ldflags="-H=windowsgui"`）。
- 启动验证：以 daemon 方式静音拉起并用 `scripts/launch-intercut.py --exe` 复用校验，进程稳定驻留无闪退（`pid=13204 visible=1 minimized=0 foreground=0`，因前台焦点保护未强抢焦点）。

## 6. 验证边界（未计入已通过）

- 连续圆角（Squircle，Windows MyGo 无渲染路径）、中英 i18n、浅色主题、移动端适配均按终稿裁决未纳入。
- 本次未重新打包正式 `dist/` 发行目录与 ZIP。
- `BV1Z81QBXESa` 样本为纯二路合集（无官方流参考），无法据此估算含官方流下的毒奶反转召回率/误报率。
- 四平台同场真实直播、有声 WASAPI 外放、以及导出 `premiere.xml` 在真实 Premiere / 达芬奇里的导入仍需单独实机验收。
