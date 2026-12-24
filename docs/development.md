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

## 画中画、回看与弹幕

- 换房保留主播 ID。仅修改偏好或摄像头裁剪区时，继续使用原拉流连接。
- 将 `settings.visual_mode` 设为 `pip`，给官方源标记 `is_official: true`。二路源可提供 `camera`，其中 `x`、`y`、`width`、`height` 为相对于源画面的 0–1 比例。播放器接口返回同步主画面、可选摄像头帧和裁剪区。无可用官方画面时回退到切源模式。
- 可用 `Session.ExportReplay` 导出最近已播放的 1–60 秒，实际可导出范围取决于源缓冲保留量。导出目录和同名 ZIP 含节目 MP4、按顺序编号的独立视频段、连续的 48 kHz 双声道 WAV、时间线 JSON 和 Premiere 可导入的 Final Cut Pro 7 XML。剪映可导入分段 MP4 与 WAV 后重建时间线。画中画已合成在视频段内，WAV 保留混剪后的连续节目音轨。[Adobe 导入说明](https://helpx.adobe.com/ee/premiere-pro/how-to/migrate-from-final-cut-pro.html)
- 经授权的本地弹幕适配器可调用 `Session.AddChat` 或向 `-chat-stdin` 写入 JSONL。每行至少包含 `source_id`，可附带本地接收时刻 `received_at`（RFC 3339）和消息 `id`。后端按直播源时钟对齐、去重并检测多房间同步峰值。结果可通过 `Session.ChatHighlights` 或实时跟踪文件的 `chat_highlights` 字段读取。峰值和画面的 `Presentation.TimelineMS` 使用同一时间轴。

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

# 画面识别与首帧渲染微基准
CGO_ENABLED=0 go test -bench 'Benchmark(Inspect|Thumbnail|LiveRecognition)' -benchmem ./internal/content ./internal/live
CGO_ENABLED=0 go test ./internal/ui/shell -run '^$' -bench BenchmarkFirstFrame -benchmem -benchtime=200ms -count=5

# 本地样本与公开赛程回归（需提前准备本地素材或网络）
INTERCUT_RUN_SCHEDULE=1 CGO_ENABLED=0 go test -count=1 -v ./internal/kpl
INTERCUT_RUN_SAMPLES=1 INTERCUT_RUN_SIDECAR=1 CGO_ENABLED=0 go test -count=1 ./...
INTERCUT_REFRESH_SAMPLES=1 CGO_ENABLED=0 go test -count=1 -run TestSilent ./internal/live
```
