# 开发与验证

在 Windows x64 的 Git Bash 中从仓库根目录运行。Go 版本见 [go.mod](../go.mod)。桌面端固定使用 MyGo `v1.0.0-beta.15`，由 Go 模块拉取，无需单独检出。

## 默认检查

```sh
bash scripts/check.sh
```

脚本关闭 CGO 和 Go 工作区覆盖，依次检查 gofmt、模块清单和校验和，再编译、静态检查并运行默认测试。需要 FFmpeg 和 ffprobe。提交前执行 `gofmt -w cmd internal scripts/pip-eval scripts/relay-corpus`。Windows 资源由 `python scripts/gen-winres.py` 从 `resources/icon.ico` 和 `mygo.json` 生成，修改图标或版本后重新生成。

界面提示音位于 `internal/ui/sfx/ic_tick.wav`、`ic_confirm.wav`、`ic_fold.wav`（48 kHz PCM16 单声道），由 `//go:embed` 打进桌面端；Android 使用同内容资源 `android/app/src/main/res/raw/ic_*.wav`。两端的“交互音效”开关默认开启并持久化，受静音、`-silent` / `silent_test`、系统静音、后台与直播有声期间门控，首次用户操作前不会创建或触碰音频设备。

## 语音和画中画资源

以下路径相对仓库根目录。模型、原生运行库和测试录制文件均须自行准备。

| 路径 | 内容 |
| --- | --- |
| `data/models/silero_vad.onnx` | 语音活动检测 |
| `data/models/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/` | `model.int8.onnx` 和 `tokens.txt` |
| `data/sidecar/sherpa-onnx/bin/` | 离线识别程序 `sherpa-onnx-vad-with-offline-asr.exe` 及配套 DLL，构建脚本还会从这里复制 `onnxruntime.dll` 和 `onnxruntime_providers_shared.dll` |
| `data/sidecar/sherpa-onnx/lib/` | `sherpa-onnx-c-api.dll` 和配套运行库 |
| `data/sidecar/ten-vad/` | Windows x64 的 `ten_vad.dll` 和同版 `LICENSE`；缺失时自动降级为更严格的原声响度门槛与 Silero |
| `data/sidecar/runtime/bin/` | 下述脚本生成的本机 WebSocket 识别服务和运行库 |
| `data/models/face_detection_yunet_2023mar.onnx` | 画中画人脸检测 |

使用 Git、ripgrep、Visual Studio 2022 C++ Build Tools 和 CMake，运行 `bash scripts/build-sidecar.sh`。脚本检出 sherpa-onnx 的 `4d40f91e`，将监听地址限定为本机回环，在 `data/work/` 构建。Go 部分仍使用 `CGO_ENABLED=0`。

## 离线混剪

复制 [示例配置](../configs/kpl.example.json) 为 `configs/kpl.samples.json`，按实际录播填写每路 `sample_path`。使用同一场比赛的素材，有官方参考声时给对应源设置 `is_official: true`。

```sh
CGO_ENABLED=0 go run ./cmd/intercut-offline -config ./configs/kpl.samples.json -out-dir ./data/output/offline

# 仅调参重排 EDL（复用对齐与转写缓存，几秒完成）
CGO_ENABLED=0 go run ./cmd/intercut-offline -config ./configs/kpl.samples.json -out-dir ./data/output/offline -min-turn 3.5 -max-turn 10 -render=false
```

## 本地回环

五路回环需要另行配置五路同期素材。以下命令使用静音模式，验证设备输出延迟时才移除 `-silent`。

```sh
bash scripts/replay.sh -silent
bash scripts/replay.sh -silent -no-official -replay-duration=90s
INTERCUT_RUN_SIDECAR=1 CGO_ENABLED=0 go test -run TestLiveSherpaRecognizesAfterRestart ./internal/asr
INTERCUT_RUN_SAMPLES=1 CGO_ENABLED=0 go test -count=1 ./...
```

回环把本地片段通过环回 HTTP 以 1× 速度送给生产播放器，并执行 60 → 30 → 12 → 60 秒切档、至少 8 秒初始跨平台偏移、8 秒断流和至少 8 秒的连续 PTS 内容前跳。输出目录为 `data/output/replay/`，包含 JSONL 事件、节目 PCM 和门禁报告。WASAPI 对比取实际回环音频与应用呈现回调。静音模式以样本时钟代替设备回环。

直播房间解析可配置 `INTERCUT_YTDLP` 和 `INTERCUT_STREAMLINK`，值为对应的官方 Windows 独立 exe 路径。未配置时优先使用 Go，再尝试程序旁的 `data/sidecar/streamlink/bin/streamlink.exe` 和按需 WebView2。显式将 `INTERCUT_STREAMLINK` 设为空值可禁用随包解析器。实时链路接受 H.264/HEVC 视频与 FFmpeg 可解码的音轨。用 `CGO_ENABLED=0 go run ./cmd/intercut -check-room <直播间URL>` 查看真实房间命中的解析层。

## 高能日志、导出与离线索引

实时导播的已听索引只认证完整播放过的语句。`Session.Highlights()` 返回按峰值倒序的副本，`SyncHighlights(ctx)` 让节目线程结算到当前有效已听上界 H，`ExportLatestHighlight(ctx, directory)` 只导出未导出且当前完整可用的最高分候选；零候选返回 `ErrNoHighlight`，有记录但均不可用返回 `ErrHighlightUnavailable`，都不会退成最近一段回看。成功后才标记已导出；发布前会复核资格撤销与留存范围。`PictureForGeneration(generation, position)` 供呈现端显式传入持有代，静音端清空旧的 available/anchor 后从新的 `RestartOutput` 基点重新累计，设备端先停止旧播放器并等待旧读取退出再创建新 decoder/player。

`cmd/intercut` 新增 `-highlight-log`、`-export-highlight` 和 `-highlight-include-text`：

```sh
CGO_ENABLED=0 go run ./cmd/intercut -config configs/kpl.samples.json -replay -silent \
  -highlight-log data/output/events.jsonl -export-highlight data/output/highlight -clip-at 90s
```

- 两种导出互斥，查房和登录对比不能与回放、日志或导出混用；摘要开关必须显式指定日志或高能导出目的地。
- 独立日志要求新文件，启动前检查它与 `-trace`、派生的 `.f32le`、导出目录和 ZIP 的冲突；创建失败立即报错。日志使用有界队列和单写入者，拥塞不阻塞混音；退出时检查 `HighlightLogError()` 与关闭错误。
- 默认不写文本。`-highlight-include-text` 只影响已认证语句的清理摘要，每句至多 48 个 Unicode 字符；新增日志和导出元数据不包含真实主播 ID、弹幕身份、链接、凭据或原始错误。
- `exportAt` 与高能触发都保留有界等待和一次性快照。短导出只验证本次产物，不替代 260 秒全程 strict 审计。

`cmd/intercut-offline` 在最终合并、桥接与 J-Cut 分配后用 `media.ProjectRenderedSegments` 投影实际 EDL 边界（与 `computeCutFrameSpans/computeAudioSeamSamples` 共用取整），`-master ffmpeg` 使用 loudnorm 切片估算并标为计划估计，不套用前瞻母带 J/L 偏移。仅最终 EDL 完整覆盖的非广告二路语句进入 `planned_edl` 高能索引，桥接或未入 EDL 的语句不作为锚句或反转两句；全源可听段（含广告、官方、桥接）仍用于 `midCutIns/midCutOuts/fadeOverlaps` 审计。索引按峰值升序、稳定键和 8 秒簇首半径聚类，不套直播 64 条或 120 秒上限。`mpc_stats.contrast_relays/complementary_relays/boomerang_payoffs` 只统计最终保留的关系；greedy 仍输出 `nil` `mpc_stats`。两种 scheduler 与 `-render=false` 都输出无文本 Top 5 摘要。

旧 schema 6 缓存仍可读取；缺少 `game_energy_source/game_energy_official_mask` 时把官方证据标为 `missing`，只用可复算的独立证据，不会把配置了官方源当成每桶有官方证据。素材不足、未生成 EDL 或只有提示信息都返回非零状态。

`cmd/intercut-review` 保留旧 `reason=="mpc"` 与 `scene_sample>audio_sample` 统计，新增 `cut_reasons`（按已提交 cut 的 `director_reason`，缺省回落原 reason）和 `heard_cut_reasons`（按有效 `cut_heard` 去重，旧 trace 以 `heard_cut_reasons_available=false` 标注不可用）。高能事件按 `run_id/id/revision` 归并，重复与旧修订不重复计数；撤销、合并、导出、过期和最终有效数分列，`boomerang_candidates` 为确认两句的不同反转键数。`-strict` 保留原失败条件；新协议出现未知引用、核心超出已听边界、缺少 `highlight_protocol`/`highlight_summary`、同一修订冲突、缺失或悬空的 `superseded` 目标、摘要与事件计数不一致或日志丢失（`dropped_count>0`）都会写入失败列表。自然 `expire` 单列为 `highlights_expired`，不计入 `dropped_count`；同一 id 从 `climax` 升级为 `boomerang` 的 `update` 会校验 `setup/payoff` 次序、范围与已听边界。接缝审计读取 `fade_samples` 时半宽为 `ceil(fade_samples/6)` 个 16 kHz 原生样本，旧 trace 缺字段沿用 240。

## 画中画、回看与弹幕

- 换房保留主播 ID。仅修改偏好或摄像头裁剪区时，继续使用原拉流连接。
- 将 `settings.visual_mode` 设为 `pip`，给官方源标记 `is_official: true`。二路源可提供 `camera`，其中 `x`、`y`、`width`、`height` 为相对于源画面的 0–1 比例。播放器接口返回同步主画面、可选摄像头帧和裁剪区。无可用官方画面时回退到切源模式。
- 可用 `Session.ExportReplay` 导出最近已播放的 1–60 秒，实际可导出范围取决于源缓冲保留量。导出目录和同名 ZIP 含节目 MP4、按顺序编号的独立视频段、连续的 48 kHz 双声道 WAV、时间线 JSON 和 Premiere 可导入的 Final Cut Pro 7 XML。剪映可导入分段 MP4 与 WAV 后重建时间线。画中画已合成在视频段内，WAV 保留混剪后的连续节目音轨。[Adobe 导入说明](https://helpx.adobe.com/ee/premiere-pro/how-to/migrate-from-final-cut-pro.html)
- 经授权的本地弹幕适配器可调用 `Session.AddChat` 或向 `-chat-stdin` 写入 JSONL。每行至少包含 `source_id`，可附带本地接收时刻 `received_at`（RFC 3339）和消息 `id`。导播评分要求非空消息 ID、有效的来源资格和当前校时版本。无 ID 消息仅保留旧版统计行为。`Session.ChatHighlights` 和跟踪文件中的 `chat_highlights` 仍可读取统计峰值，时间轴与 `Presentation.TimelineMS` 一致。

用五路录播回环验证回看导出，`-export-replay` 须指向尚不存在的目录。

```sh
CGO_ENABLED=0 go run ./cmd/intercut -config configs/kpl.samples.json -replay -silent \
  -export-replay data/output/test-clip -clip-length 20s -clip-at 50s
```

## 扩展回归与基准测试

除 `bash scripts/check.sh` 覆盖的默认单测外，可按需运行故障矩阵、基准测试和依赖本地录播的回归测试（均为静音模式）：

```sh
# 故障矩阵与实时导播压力测试
CGO_ENABLED=0 go test -v -count=1 -run 'TestFault|TestTier|TestRetime|TestRapidCut|TestReturnCooldown' ./internal/live ./internal/media

# 导播升级相关包（含命令行参数、离线索引与 review 兼容测试）
CGO_ENABLED=0 GOWORK=off go test -count=1 ./internal/director ./internal/live ./internal/media ./cmd/intercut ./cmd/intercut-review ./cmd/intercut-offline

# 离线排序、非零起点、缓存复用与贪心对照（先准备 configs/kpl.samples.json）
mkdir -p data/output
out=$(mktemp -d data/output/director-check-XXXXXX) || exit 1
CGO_ENABLED=0 go run ./cmd/intercut-offline -config configs/kpl.samples.json -out-dir "$out/offline" -render=false
CGO_ENABLED=0 go run ./cmd/intercut-offline -config configs/kpl.samples.json -out-dir "$out/greedy" -render=false -scheduler greedy
# 默认 MPC 离线审计 midCutIns/midCutOuts/fadeOverlaps 应为 0；edl.json 含 highlights 与 retained 关系计数
# greedy 对照保留原排片与 nil mpc_stats，不把非零审计计数掩盖成成功

# 画面识别与首帧渲染微基准
CGO_ENABLED=0 go test -bench 'Benchmark(Inspect|Thumbnail|LiveRecognition)' -benchmem ./internal/content ./internal/live
CGO_ENABLED=0 go test ./internal/ui/shell -run '^$' -bench BenchmarkFirstFrame -benchmem -benchtime=200ms -count=5

# 本地样本与公开赛程回归（需提前准备本地素材或网络）
INTERCUT_RUN_SCHEDULE=1 CGO_ENABLED=0 go test -count=1 -v ./internal/kpl
INTERCUT_RUN_SAMPLES=1 INTERCUT_RUN_SIDECAR=1 CGO_ENABLED=0 go test -count=1 ./...
INTERCUT_REFRESH_SAMPLES=1 CGO_ENABLED=0 go test -count=1 -run TestSilent ./internal/live
```

## Windows 启动和绘制

保留两个用相同参数构建的可执行文件，先确认两个版本都没有运行。下面的脚本会打开真实窗口，用内置名单和独立的临时工作区静音启动，只向自己启动的窗口发送关闭请求。每轮交换运行顺序，避免总让一个版本先启动。

```sh
python -X utf8 scripts/measure-startup.py --runs 7 tmp/before.exe tmp/after.exe
python -X utf8 scripts/measure-startup.py --page guide --runs 7 tmp/before.exe tmp/after.exe
python -X utf8 scripts/measure-startup.py --page light --runs 2 --profile tmp/before.exe tmp/after.exe
CGO_ENABLED=0 GOWORK=off go test ./internal/ui/shell -run '^$' -bench 'Benchmark(SoftwareFirstFrame|StageMonitor|PageRoundTrip)' -benchmem -count=3
```

每次都新建进程，保留系统文件和图形驱动缓存。计时从创建进程前开始，`visible_ms` 记录主窗口可见，`responsive_ms` 记录可见后首次响应 `WM_NULL`。后者不能证明首个交互动画已完成。首次运行单列，比较多轮中位数时使用相同的分辨率、显示缩放和电源模式。速度增幅按「旧耗时 ÷ 新耗时 − 1」计算。

`--profile` 单独打开 MyGo 的 `MYGO_FRAME_STATS=all`。每项依次为帧号、绘制及提交耗时（毫秒）、绘制路径。`max_dispatch_ms` 是窗口可见后 3.5 秒内采样到的最长消息等待时间。统计本身会产生开销。首个 CPU 帧、首次 GPU 提交和后续动画分别观察，不能用绘制耗时代替显示器实际帧间隔。

`BenchmarkFirstFrame` 仅测 MyGo Tester 的重复挂载与绘制。`BenchmarkSoftwareFirstFrame` 额外测量 250% 缩放下的 CPU 栅格化。两者均不含 Windows 建窗和实际显示。`BenchmarkStageMonitor` 分开模拟三路直播状态不变和每次变化的情况。`BenchmarkPageRoundTrip` 测量从首页打开设置、主播库或舞台再返回的开销，使用测试时钟推进动画。

## 桌面绑定与导出目录

`cmd/intercut/desktop.go` 在窗口 `Configure` 中注入 `shell.State` 的四个桌面回调：

- `st.Replay` 返回当前 `*live.Session`（未开始时为 nil），只在 UI 线程读取；导出 goroutine 只持有接口值。
- `st.Post` 通过 `win.Update` 投递回 UI 线程，上下文已取消时丢弃。
- `st.NewExportDir` 指向 `newDesktopExportDir`，默认根目录为 `%USERPROFILE%\Videos\Intercut`。`newExportDirAt(root, kind, now)` 只接受 `highlight` 或 `replay`，只创建根目录并返回尚不存在的 `intercut-<kind>-YYYYMMDD-HHMMSS` 路径；目录或同名 `.zip` 冲突时依次尝试 `-2` 到 `-99`，全部占用则报错。目标目录由 `media.WriteReplay` 创建。
- `st.OpenPath` 调用 `mygo.Shell.OpenPath`，不使用 `os/exec` 或资源管理器命令行。

导出路径不写入 workspace 配置，`internal/config` 不参与。

## 桌面绑定与设计门禁验收

```sh
export CGO_ENABLED=0 GOWORK=off
gofmt -w cmd/intercut
go build ./...
go test -count=1 ./cmd/intercut/...
go test -count=1 ./internal/ui/theme ./internal/ui/components ./internal/ui/shell ./internal/live ./internal/media
git diff --exit-code HEAD -- go.mod go.sum
```

设计门禁与静态边界由 `bash scripts/check.sh` 与 `TestDesignBoundaries`、`TestNoInlineSVGOutsideIcons`、`TestIconsValidAndNoPencil`、`TestSpecimenIncludesDesignCalibration` 覆盖；本轮回归含 `TestNewExportDirAt`、`TestReplayExportF9`、`TestReplayPopoverRows`、`TestStageSteer*`。实机窗口按 `python -X utf8 scripts/launch-intercut.py` 启动并用 `--status` 核对。
