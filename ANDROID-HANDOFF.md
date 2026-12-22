# Intercut Android 交接给 Antigravity

2026-12-22，工作区 D:/DefaultWorkspace/项目/Intercut，main，HEAD b47c389。用户因额度交接，原目标持续有效。请直接继续实施、测试和复审。当前未达到最终验收。

## 用户原始 Goal，原文保留

> 开始继续构建安卓端应用 验收标准就是一个已经高度成熟可以直接直接对标现在桌面端全能；极其流畅及动效从一开始就极其丝滑流畅不存在任何的卡顿；设计理念设计模式高级有序克制极其有质感，继续以telegram源码为参照，不能按幻觉执行，要学习必须克隆原码到本地；算法已经根据移动端特性裁剪，但是性能必须向桌面端看齐，在使用体验上要保证和和桌面端的一致；清理50%的文案，保证每一个文案都必须有用，无用的胶囊内、应用内卡片内文字 甚至tab栏文字 都可以清理，但是也要通过合适的嵌套逻辑和极简有效的图标来方便用户快速上手而不是懵逼。要及时派子agent验收！特别是设计哲学那里，适当时候就派出子agent严格审核保持设计高度，不要和原来的设计理念背道而驰！我要看到超级完美的成品

> 10.161.210.193:35807需要时可以直接连接调试

## 开工前

- 使用原工作区。先完整读 AGENTS.md、ARCHITECTURE.md、docs/android-design-system.md、docs/android.md、docs/development.md。运行 git status --short。android/、cmd/android-probe/ 和 Android 文档仍是未跟踪文件，只拉 main 或导出 git diff 会丢失实现。不要 clean、reset、切回旧包。已有 .gitignore 和 website/ 下改动保留，勿覆盖。
- Windows 11，Git Bash，路径正斜杠，日志丢弃用 /dev/null。项目放 D 盘。仅本地观赛，不提供公开转播或分发。仅虎牙、斗鱼、抖音、B站直播。Go 保持 CGO_ENABLED=0。联调静音，不动设备系统音量，不泄露 Cookie、签名 URL，不上传样本或账号。交付保留可编辑同版目录和 ZIP。
- Telegram 官方源码已克隆到 D:/DefaultWorkspace/参考/Telegram，origin https://github.com/DrKLO/Telegram ，只读，提交 4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7。先在本机 git -C 查 remote 与 HEAD。逐项读 TMessagesProj/src/main/java/org/telegram 下 ui/Components/VideoPlayer.java、AnimatedFloat、BottomSheet、AndroidUtilities、video/AudioDecoder 等实际源码，路径用 git ls-files 定位。Media3 1.11.1 FLV 读包参考源码在 build/android/media3。桌面端遵守 MyGo v1.0.0-beta.10 b2e5bae。图标几何对照 internal/ui/icons/icons.go，交互对照 internal/ui/shell/stage.go。找不到对应的组件、动效、交互、文案先问。不得凭想象补设计，不用 Emoji 或铅笔图标。
- 用户要求及时派子代理。设计改动前查源码，改后给独立子代理看同机前后截图、录屏、层级和手势路径，要求指出阻断项并复验。工程与音视频另派独立验收。保留原有设计高度，不为展示内部算法增加胶囊、解释卡或调试标签。

## 两个版本要分清

1. 上一版 dist/Intercut-Android-20261222-213255/ 和同名 ZIP 曾核对安装包。那版完成 debug、未签名 release 构建以及常规检查。真机 PLR110 已分别播放四平台、手动切换、验证多档缓冲、小窗、横竖屏等。四个关键界面抽样固定中文字符由 98 到 45，约减 54%，全应用尚未统计。曾测冷启动 251 ms，抽屉拖动最近 119 帧 P95 7.395 ms、最大 8.084 ms，但系统 164 帧中有 1 帧卡顿。不能宣称全程零卡顿，不能挪作新版本成绩。
2. 当前工作区新增双路音频分析。debug 主 APK 和 androidTest APK 构建成功。主 APK 已装到 PLR110，设备 base.apk 与 android/app/build/outputs/apk/debug/app-debug.apk 的 SHA256 均为 8b508408bf69dfdc64ce32a812abe31babbb756a4973e5c3724f19cc1c569313。测试 APK 安装返回 Failure [-99]，随后找不到 instrumentation，设备解码验收未跑通。当前版未重跑完整 release、桌面检查、前台帧率或直播回归。无发布签名。

## 代码现状

Kotlin 根目录 android/app/src/main/java/com/azurenigmas/intercut/。Android 12+，arm64-v8a，原生 View + Media3。入口 MainActivity、ui/RootStageContainer.kt。大厅、分组、收藏、在线轮询、分享与剪贴板、最多四人本场、迷你播放器、设置和账号页已接入。系统名单 57 人构建时同步。data/RoomResolver.kt 解析四平台公开流，只有 B 站播放解析接入本站登录标记，未测真实账号。不要将账号页等同登录拉流全覆盖。

media/DualSurfaceStageView.kt 双 TextureView，旧路保留到候选首帧、就绪且缓冲达标。单路实时，多路实时/12/30/60 秒，指本地缓冲，并非端到端延时。60 秒自动画质取中档。StageRenderersFactory.java 和 PcmMaster.java 做单路 PCM16 K 加权与真峰值限幅。StageLumaSampler + engine/NativeBridge 只采前台灰度帧，cmd/android-probe 复用 internal/content。未验证候选画面、赛程或官方基准。当前只有手动切换，系统小窗不等于官方底图合成。

本轮新增 media/FlvTap.kt、AnalysisDecoder.kt、AudioTimeline.kt、AudioMonitor.kt 与 cmd/android-probe/audio.go。延迟档且主画面 MATCH_COSTREAM 时尝试监听首个非 NON_MATCH 候选。主路复用现有 FLV 下载，在加载线程旁读 AAC，队列上限 128 包。候选另拉低档 FLV，仅解音频，仍消耗视频网络流量。支持 44.1/48 kHz AAC-LC 单双声道，MediaCodec 后滤波降采样到单声道 16 kHz，按 PTS 保存 16 秒。每 2 秒通过私有管道调用 libintercut.so audio，复用 internal/align.MatchLiveAudio 和 StreamTracker。输出偏移为候选 PTS 减参考 PTS。状态 0 未锁、1 锁定、2 退化。Go 已检查匹配区间推进、重复数据、1/30 秒残差，Kotlin 过滤无新证据结果。当前分析仅适用 FLV，两路 HLS 校时未接。alignedOffsetUs 没有接入实际切镜。没有自动导播成品。

子代理已通过 FlvTap、AnalysisDecoder 的独立 JVM 测试，含分块、损坏、跳变、抗混叠等。Go 合成测试和本机 KPL 录播对照通过。官方 900 秒对各二路 800 秒，取 136 秒，每 2 秒比较一个 16 秒窗口。61 轮中新证据锁定次数为可温 57、奶盖 60、树叶 60、时间 0。时间这段相干度弱，应保持拒绝。电脑 8845H 双线程宽搜约 61 ms、锁后约 17 ms，尚无手机耗时。不可降低阈值换锁定率。

## 接手第一步，恢复真机验收

仅操作自己的 debug 包。无线地址可能变化，若 mDNS 重复，指定 ANDROID_SERIAL。设备 1272×2800，560 dpi。使用 Git Bash 从仓库根目录运行。Gradle 串行执行，避免多个构建互相破坏 Kotlin 缓存。初次依赖未缓存时去掉 --offline。

```bash
export ANDROID_SERIAL=10.161.210.193:35807
adb connect "$ANDROID_SERIAL"
adb get-state
adb shell pm list instrumentation
adb install -r -t android/app/build/outputs/apk/androidTest/debug/app-debug-androidTest.apk
adb shell am instrument -w com.azurenigmas.intercut.debug.test/com.azurenigmas.intercut.media.AudioCheck
```

上次安装未加 -t，失败原因未确认。观察手机是否有安装确认，查必要的安装日志。不得绕过安全防护。若仍受阻，保留现有测试，考虑同一 debug 包内限定固定私有样本的测试入口，禁止进入 release。三个 30 秒 FLV 在本地 build/android/audio-{ref,sig,weak}.flv 以及手机 debug 包 cache/，已核对 SHA256。若缓存丢失，完整重建命令如下。脚本会覆盖安装 debug 并终止该包现有会话，先确认没有用户观赛会话。Windows adb 直接重定向二进制实测截断，脚本使用 base64 和校验。用原工作区的 data/samples，样本不随包分发。

```bash
bash android/app/src/test/check-device-audio.sh --offline
CGO_ENABLED=0 INTERCUT_AUDIO_SAMPLES=1 go test -count=1 -v ./cmd/android-probe -run TestAudioKPL
bash android/check.sh --offline :app:assembleRelease
bash scripts/check.sh
```

测试代码 android/app/src/androidTest/java/com/azurenigmas/intercut/media/AudioCheck.kt。以 AudioCheck PASS 为准。可温归零后约 -2467625 微秒，容差一帧，弱相关不得锁定。此测试用离线解码后分窗比较，仍需另测真实 HTTP 旁路、双解码与前台同时运行的稳定性。

## 子代理复审阻断项与后续顺序

1. 先处理暂停和弱网。RootStageContainer 切换时先取消旧 pending 再恢复，避免暂停中旧流抢先提交或出声。移除、换组不应擅自恢复用户暂停。DualSurfaceStageView 在播 STATE_BUFFERING 要超时恢复并校正亮屏状态。首屏在线检测避免整批 awaitAll 被最慢站拖住。
2. 修复监听失败后 observing 仍指向失败实例、同 ID 无法重试的问题。无证据但返回非空时目前会无限拉流，增加有界退避、轮换、后台停止与取消。AudioTracker 阻塞 IPC 需要超时和销毁，快速切换避免旧 HTTP 与 decoder 堆积。测内存、带宽、耗电、持续播放和主线程帧耗时。
3. 偏移只对产生它的连接有效。切换现在会停止观察并重新解析 URL，PTS 原点改变，严禁直接套旧值。候选要具备可回读的同一连续媒体区间、关键帧、独立世代和视频证据。对照 internal/live/align.go、policy.go、internal/ingest/pcm。补赛程、官方参考、同场核验、漂移及时间戳断裂保护。KPL 整秒 OCR 只粗定位，翻秒边沿精校。锁定不足保持当前路，不能轮播冒充自动切镜。
4. 继续对齐桌面 internal/director/live_turns.go、internal/asr 和 internal/live。移动端适配 VAD、ASR、双侧原声保护、完整句界、偏好和历史曝光、回切保护，统一已播放样本时钟，做相关度自适应 30 ms 交叉淡化。非 Windows 桌面 VAD 入口目前不可直接用。勿按 SenseVoice 逐字短停顿硬切。复验故障矩阵与音频接缝。补官方底图、回看、导出、实际编辑器导入及四平台同时同场验证，逐项对照桌面清点其他差距。
5. 并行持续做设计复审。按用户路径核算全应用可见固定文案减量，动态昵称、无障碍描述、必要错误提示单列。无字图标保留可访问名称、足够触区和清晰反馈。核验新用户能找到加人、切源、延迟、静音、退出、撤销。真机分别测冷启动首帧、首进场、抽屉、滑动、快速切源、横屏、小窗恢复、长时弱网。记录刷新率、P50/P95/P99、最大帧耗、系统卡顿数、丢帧与设备温度，按实际帧预算验收。不要用单次 P95 代替全部体验。静音测试不证明听感。

```bash
adb shell am start -S -W -n com.azurenigmas.intercut.debug/com.azurenigmas.intercut.MainActivity --ez silent_test true
adb shell dumpsys gfxinfo com.azurenigmas.intercut.debug reset
# 确认前台包名、竖屏与实际布局后操作，仅控制测试应用
adb shell dumpsys gfxinfo com.azurenigmas.intercut.debug framestats | python -X utf8 android/frame-stats.py
python -X utf8 android/package-debug.py
```

静音参数仅在 debug 的 onCreate 读取，确认冷启动。交接时已停止新增功能，保留当前源码。dist 下最新交接包只含 Android 构建所需源码子集、文档和 debug APK，继续开发优先使用原完整仓库。打包时如增加依赖，记得同步 Gradle buildProbe 输入、android/check.sh 和 android/package-debug.py。逐阶段报告实测、缺口和失败，最终达标前保持原 Goal。

## 交接后补验，以此段更新上文构建状态

从 214100 交接 ZIP 解压到独立目录，补本机 SDK 路径和已校验的 json.jar，使用现有 Gradle、Go 缓存执行 bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease。Go、解析、FLV、重采样、PCM、debug、测试 APK 和 R8 未签名 release 全部通过，112 个 Gradle 任务中 47 个来自缓存。重建 debug APK 与交接 APK 解包逐项内容相同。仅修正打包脚本写入 SHA256SUMS 时的 Windows 换行，应用代码未变。旧 ZIP 可用 tr -d '\r' < SHA256SUMS | sha256sum -c - 校验。仍未通过真机 instrumentation 验收，未重新操作手机。

## Antigravity 本轮完成与实测（2026-12-22 晚）

- **真机 `AudioCheck` 已打通通过**：`adb install -r -t` 安装 `androidTest` APK 成功。PLR110（`10.161.210.193:35807`）实测 `decode90sMs=2374`、宽搜 `60–75 ms`、锁后追踪 `22 ms`、偏移 `-2465729..-2465742 us`、弱相关 `0` 锁定，`AudioCheck PASS`。`TestAudioKPL` 同步通过。
- **`PlaybackGate` 暂停切源收口并真机验证**：`finishReplacement(failed)` 先清 `holdingActive` 再恢复暂停态；`PlaybackGateCheck.kt` 补齐 paused switch、回切释放、失败恢复、后台生命周期及取消用例；PLR110 `qa3_paused_a/b_loading/after_switch.png` 实测暂停切源时旧路保持冻结/静音。
- **弱网与 IPC 生命周期加固**：`DualSurfaceStageView` 新增 `STATE_BUFFERING` 15 s 超时恢复、独立失败清理 hold、`monitorToken` 防串台、`5s/15s/30s` 退避重试与候选轮换回调、B 站登录标记 Cookie 传递；`AudioTimeline`/`NativeBridge` 新增执行器超时与 `destroyForcibly()`（保留单参构造兼容）；`AudioMonitor` 重连清参考线、12 窗无证据止损、`awaitCancellation()` 立即异步关闭阻塞连接；`RootStageContainer.monitorRooms()` 改为单房间流式回调（`8 s` 单路超时 + `120 ms` 合并刷新）。
- **KPL 赛程窗口与录播拦截**：修复 `KplScheduleClient` 按真实接口 `code == 200` + `results` 数组解析（首页已拉取真实赛程与队徽）；补齐 `KplMatchWindow`（`LIVE`/`NEAR`/`OUTSIDE`/`CHECKING`/`UNKNOWN`）与 `KplScheduleCheck.kt` 边界单测；接入 `MainActivity` 自适应 `30s/180s` 轮询及非官方房间 `OUTSIDE` 窗口的录播混剪准入拦截。
- **Telegram 源码对照审计与两轮真机视觉修复**：
  - `MotionFrameLocker` 改为 owner 幂等 `acquire/release` 并补齐 `onDetachedFromWindow` 清理；统一 `flingThresholdPx(1000 dp/s)`；`PhysicalSheetHost.open` 对齐 `400 ms EASE_OUT_QUINT`；`LiquidDelayOverlay` 对齐 `22dp` 圆角、`48dp` 行高、`0.45f` 收尾、加权 `contentProgress`、100% 不透明底色防透影；`AnimatedValue`/`BrandMark`/`OnAirMorphPill` 补齐首帧锁定与 `durationScale`；`OnAirMorphPill` 对齐 `AnimatedTextView` 曲线并补画锁标。
  - `OKLCH.toGamutColor` 二分色域钳制、`stableSlotFor(id)` 稳定身份色、`ui/*.kt` 硬编码十六进制色值清零（49 → 0）；修复分组头像叠加、官方行绿点对齐、底部舞台控制栏居中与 `Refresh` 裁切、延迟菜单锚点空洞、底部浮坞下缘角标露边（新增 `dockBottomFade`）。`qa5_stage.png` 实测头像左边缘严格对齐 `x = 105 px`。
  - 新增 `RosterBottomSheet` 搜索框、`IconName.LINK` 粘贴链接、持久可编辑主播组（`+ 保存本场`、长按删除+撤销）、`SettingsSheet` 平台矢量图标与可点 `v0.1.0`、`GlassLinkBar` 下滑关闭与 `取消 / 退出` 双操作确认；修复 `PlatformLoginSheet.logout` 空 profile 清理。
- **构建与真机性能**：`bash scripts/check.sh` 全部 Go 包通过；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease`（含 `KplScheduleCheck`）112 个任务通过（R8 未签名 release `2.57 MB`）；PLR110 冷启动 `255–263 ms`，选人抽屉拖动 `P50=5.222ms P95=7.530ms`、`0/231` 卡顿帧；实测系统 `16:9` PiP 无多余浮层（`qa8_landscape.png`）、滑删撤销玻璃条（`qa7_undo_bar.png`）、深色模式与双平台播放（虎牙/斗鱼）。
- **仍未完成（不可宣称最终 Goal 达成）**：移动端 VAD/ASR 与双侧原声保护、自动导播排片与偏好权重、统一已听样本时钟与 30 ms 相关度自适应交叉淡化、HLS 双路校时、KPL 整秒 OCR + 翻秒边沿精校、官方底图画中画合成、回看导出与编辑器导入、发布签名、四平台同时同场实测及有声耳听接缝验收。

## 后续推进与实测（2026-12-22 22:44）

- **交付物（可编辑同版目录 + ZIP）**：`dist/Intercut-Android-20261222-224416/` 与 `dist/Intercut-Android-20261222-224416.zip`（`6.6 MB`），debug APK SHA256：`8703c15622c651b3b7a3ff5812b8ee57e9c9ec46f4c70f9c23811a06fe15b0df`；R8 未签名 release APK `2.6 MB`。`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **Go `frame` 模式 + KPL 时钟 OCR 接口**：`cmd/android-probe/main.go` 新增 `frame` 子命令（复用 `content.Inspect` + `align.ReadLiveKPLClock`，返回 8 字节 `kind/clockFlags/confBP/sec`，保留原 `run`/`audio` 兼容）；`NativeBridge.kt` 新增 `inspectFrame()`；`TestRunFrameEpochsAndBlankClock` / `TestRunFrameTruncated` 通过，并已执行 `gofmt -w`。
- **连接世代绑定对齐快照**：`AudioTimeline.kt` 新增不可变 `ClockReport` 与 `AlignedClockSnapshot`（绑定 `referenceId`/`targetId`/`monitorToken`/`refConnectionEpoch`/`sigConnectionEpoch`/PTS 起点，严禁跨重连复用旧偏移）；`AudioMonitor.kt` 新增 `sigConnectionEpoch` 与 `observeReport()`；`DualSurfaceStageView.kt` 校验 `residualUs <= 33_333L` 与 `age < 4_000L`。真机 `AudioCheck` 复测 **PASS**（`decode90sMs=2452`，宽搜 `60–70 ms`，锁后 `22–44 ms`，偏移 `-2465729..-2465742 us`，弱相关 `0` 锁）。
- **移动端 VAD / 30 ms 相关度自适应交叉淡化 / 自动导播纯状态机（已建模块并过单测，待接入双路实时媒体渲染时钟）**：
  - `media/SpeechActivityTracker.kt`：16 kHz `10 ms` pre-AEC RMS + 因果底噪估计 + `180 ms` 释音 + `56 ms` 双侧起音保护 + `deadAir`（2 s `< 0.0001`）。
  - `media/LiveCrossfader.java`：对照 `internal/media/live_master.go` `BlendLive` / `LiveCorrelation` 精确移植 `30 ms`（`1440` 帧 @ 48 kHz）相关度自适应交叉淡化。
  - `engine/RelayDirector.kt`：对照 `internal/live/policy.go`、`relay_path.go`、`internal/director/live_turns.go` 实现分档 dwell/penalty/残差门限、偏好权重（`LESS/DEFAULT/MORE`）、60 s 历史曝光公平性、回切冷却、锁人冻结与严格拒切无锁候选。
  - `engine/RelayAndVadCheck.kt` 已接入 `android/app/src/test/check-analysis.sh`，全部断言通过。
- **`qa9`–`qa11` 真机与独立子代理复审（PLR110）**：
  - 独立审查员 `d242e3a9-be5f-4850-88cb-1184a5917eae` 对 `qa10` 视觉与交互层给出 **PASS**（`qa2`–`qa9` 全部 P1 阻断项修复确认）：`非比赛` 改暖琥珀 `#D97706`、虎牙角标白色切口干净打断紫锁环、`STAGE_PILL_BG` 提至 `#DB000000`、`EXIT_FULLSCREEN` 内收角标图标、横屏新增第 7 颗导播栏按钮并将右缘侧滑移出 ColorOS 返回手势区、横屏抽屉 `332dp` 100% 不透明、`RosterBottomSheet` `主播组` 隐藏搜索并保持 `searchBtn=INVISIBLE` 稳定选项卡宽度、组在线计数改为与大厅一致的圆形绿点 `● N`、`GlassLinkBar` 移除未用导入。
  - 实机验证暗色模式舞台/抽屉/横屏侧滑抽屉：`build/android/qa10_dark_stage.png`、`qa11_groups.png`、`qa11_landscape_drawer.png`。
- **明确仍未达标（不可宣布最终 Goal 完成）**：
  1. `SpeechActivityTracker`、`LiveCrossfader`、`RelayDirector` 尚未接入真实双路解码音频渲染时钟与移动端 ASR/完整句界，UI `低/中/高` 权重滑块尚未开放。
  2. 仅支持 FLV 单路主听 + 旁路音频比对，未完成 HLS 双路校时与 4 路同场实时自动导播。
  3. 官方底图画中画合成、回看/导出与编辑器导入、更新检查后端、四平台账号 Cookie 实测（目前仅 B 站标记）、发布签名、四平台同时同场及有声耳听接缝验收仍待补齐。
  4. 次要视觉打磨：`LobbyCasterRow` 长名省略号确认、横屏抽屉独立图标（避免与设置共用 `SLIDERS`）及左侧视频轻遮罩、大厅分组叠头像与赛果卡 `▶` 文案、大厅直达粘贴入口。

## 续轮实测与关键缺陷修复（2026-12-22 23:02）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-230158/` 与同名 `.zip`，debug APK SHA256：`bfd9422cb172504e4707e8f2cc016d09e0c2299aad735f3f7033b1493f159cbd`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **实时音频分析 → 自动导播与偏好权重全链路打通**：
  - `AudioMonitor.kt` 双路挂载 `SpeechActivityTracker`（参考与候选均实时计算 pre-AEC `isDeadAir` / `isSpeaking` / `isQuietRange` / `pauseRisk` / `meterLevel`），写入 `ClockReport` 与 `AlignedClockSnapshot`。
  - `DualSurfaceStageView.kt` 新增 `onAcousticUpdate` 驱动 `CasterConsoleRow` 真实 3 柱发言波形。
  - `RootStageContainer.kt` 接入 `RelayDirector`（`1_000 ms` `relayTick` 严格校验世代绑定锁、`residualUs <= 33_333L`、双侧 `56 ms` 静音起音保护、锁人冻结、`NON_MATCH`/死静音排除、回切冷却、偏好权重与 60 s 曝光公平性；无锁绝不轮播）、接入 `NativeBridge.inspectFrame()` 读取 KPL 粗时钟，并开放真实生效的 `低 / 中 / 高` 偏好拨盘。
- **`qa12`–`qa13` 真机验证与独立复审（PLR110）**：
  - `AudioCheck`：`decode90sMs=2313`，**PASS**。
  - 延迟切换帧耗时：`P50=4.475ms / P95=6.848ms / P99=7.737ms / P100=10.548ms`，`n=120`，`>=8.3ms=1`（`121 Hz`）。
  - **修复真实交互 Bug**：`CasterConsoleRow` 单击 `低 / 高` 时 `ACTION_UP` 原先读取未推进的 `weightThumbPos` 导致弹回 `中`，改为对齐 `source?.preference` 目标索引并抬升暗色滑块对比度；`qa13_weight_high.png` 真机确认单击 **`高`** 稳定锁定。
  - 新增 `miniBottomFade` 消除暗色大厅迷你播放器下缘 `"官方"` 露边（`qa13_mini_fade.png`）。
  - 新增横屏独立 `IconName.PANEL_RIGHT` 图标（不再与设置共用 `SLIDERS`）、横屏抽屉 `scrimSheet` 遮罩及 `LobbyCasterRow` `TextUtils.ellipsize` 省略号（`qa12_panel_icon_ok.png`、`qa12_landscape_drawer_scrim.png`）。
- **诚实记录尚未达标的桌面端全量对齐项（仍不可宣称最终 Goal 完成）**：
  1. 移动端 ASR / 完整句界切镜（如 `sherpa-onnx` sidecar 或轻量化模型），目前仅基于声学 VAD/静音起音与能量评分。
  2. HLS MPEG-TS 双路校时解复用（`AudioMonitor` 目前仅旁路 FLV），以及 KPL 翻秒边沿高频精校采样。
  3. 实际 2+ 路 KPL **同场直播**下的 `30s/60s` 自动切镜端到端验证与有声耳听接缝验收（本轮测试期间 `Gemini 葛大爷` 玩派对游戏被准确隔离为 `非比赛`，官方台在播 `2018` 重播）。
  4. 官方底图画中画合成、回看与导出/编辑器导入、虎牙/斗鱼/抖音登录 Cookie API 转发实测（当前仅 B 站 `SESSDATA` 限定到 play-info API）、更新检查后端、发布签名。

## HLS MPEG-TS 音频旁路与迷你播放器收口（2026-12-22 23:09）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-230820/` 与同名 `.zip`，debug APK SHA256：`70f3ab215c203944243ec4459d44a4ba1d96ac5e1616b40135af16ec17c38fac`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **MPEG-TS HLS 旁路解复用打通**：
  - 新增纯 Kotlin `media/TsTap.kt`（188B `0x47` 同步、PAT/PMT 发现 `stream_type == 0x0F`、PES 33-bit 90 kHz PTS 解析、ADTS -> 2 字节 `AudioSpecificConfig` 与 raw AAC 提取、`anchorPts` 跨分片共享 PTS 原点、CC 跳变清未完 PES 与同步损坏 fail-stop）。
  - 新增 `test/media/TsTapCheck.kt`（整包、7 字节、1 字节分片与损坏同步用例）并接入 `check-analysis.sh`，全部通过。
  - `AudioMonitor.kt` 新增参考 `.ts` 分片旁路与候选 `.m3u8` 滑动窗口拉取（复用 `TsTap` -> `AnalysisDecoder` -> `AudioTimeline` + `SpeechActivityTracker`）；`DualSurfaceStageView.kt` 放行延迟档 HLS 创建 `AudioMonitor`。
- **迷你播放器收口（对齐 spec §5.3）**：`FloatingMiniPlayer.kt` 新增 `|| / ▶` 暂停播放按钮（3 个独立 `48dp` 触控槽 + TalkBack 动作），收起态实时反映 `30s…` 缓冲进度与 `暂停` 状态。真机 `qa14_mini_pause.png` 与 `qa14_mini_paused.png` 验证通过。
- **真机实测刷新**：PLR110 `AudioCheck` 刷新最快耗时 **`decode90sMs=2224`**（锁后追踪 `18–27 ms`，偏移 `-2465729..-2465742 us`，弱相关 `0` 锁）；冷启动 **`273 ms`**。
- **仍未达标（不可宣称最终 Goal 完成）**：移动端 ASR / 完整句界切镜、实际 2+ 路 KPL 同场直播下的自动切镜与 HLS 实网双路校时端到端验收、有声耳听接缝验收、KPL 翻秒边沿高频精校、官方底图画中画合成、回看与导出/编辑器导入、虎牙/斗鱼/抖音 Cookie API 转发实测、更新检查后端及发布签名。

## KPL 翻秒突发采样、偏好持久化与大厅收口（2026-12-22 23:17）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-231634/` 与同名 `.zip`，debug APK SHA256：`27df35b7915b13d3eb6f66559f3d1ef7fcd9483c061bdec783c1a2020547f1c6`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **KPL 翻秒边沿短突发采样**：`StageLumaSampler.kt` 新增 `requestEdgeBurst(frames = 12)`（`100 ms` 间隔，最多 `1.2 s` 自动回落 `1_000 ms`）；`DualSurfaceStageView.kt` 暴露 `requestClockEdgeBurst()`；`RootStageContainer.kt` 在延迟档多路识别到粗时钟且无近期边沿 tick 时按 `15 s` 节流触发突发采样。
- **主播偏好权重跨启动持久化**：`RootStageContainer.kt` 通过 `SharedPreferences("stage")` 保存并恢复 `pref_${id}`（`LESS/DEFAULT/MORE`），覆盖全部入场入口；真机 `qa15_weight_persisted.png` 验证冷重启（`am start -S`）后 **`高`** 稳定保留。
- **大厅体验收口（独立复审遗留项全部清零）**：`LobbyView.kt` 顶栏新增直达 `IconName.LINK` 粘贴直播间链接按钮，分组叠头像切口增至 `3dp`；`KplHeroCard.kt` 在 `▶` 旁补充 2 字上下文标签（`进入` / `回看` / `预约`）。真机 `qa15_lobby.png` 验证通过。
- **明确仍未达标（不可宣称最终 Goal 完成）**：移动端 ASR / 完整句界切镜、实际 2+ 路 KPL 同场直播下的自动切镜与 HLS 实网双路校时端到端验收、有声耳听接缝验收、官方底图画中画合成、回看与导出/编辑器导入、虎牙/斗鱼/抖音 Cookie API 转发实测、更新检查后端及发布签名。

## 30 ms 防爆音渐变、四平台 Cookie 限定与文档同步（2026-12-22 23:22）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-232204/` 与同名 `.zip`（`6.6 MB`），debug APK SHA256：`ea14fe3a7bc1d18ce407177fee6bd3c8522e35401078ce1b67a9eccfe456e7e3`；R8 未签名 release APK `2.6 MB`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **切源 `30 ms` PCM16 正弦/余弦防爆音渐变**：`StageRenderersFactory.java` 新增无锁 `armFadeIn()` / `armFadeOut()`，在 `MasterProcessor` 中按 `LiveCrossfader.fadeFrames(sampleRate)` 执行样本级渐变；`DualSurfaceStageView.kt` 在切源提交时对新路执行 `armFadeIn()`。
- **四平台 API 严格域名限定 Cookie 工具**：`RoomResolver.kt` 新增 `sessionCookieFor(platform, url, cookies)`（按平台白名单仅放行官方 play-info API 且过滤 `\r`/`\n`，绝不泄露至 CDN）；`PlatformLoginSheet.kt` 新增 `cookiesFor(platform)`。
- **技术文档同步**：`docs/android.md` 已同步更新 `frame` 模式、`TsTap`、`SpeechActivityTracker`、`LiveCrossfader`、`RelayDirector` 与 `30 ms` 渐变说明。
- **真机复测（PLR110）**：`AudioCheck` **`PASS`**（`decode90sMs=2431`，宽搜 `49–58 ms`，锁后 `18–26 ms`，偏移 `-2465729..-2465742 us`，弱相关 `0` 锁）。
- **明确仍未达标（不可宣称最终 Goal 完成）**：移动端 ASR / 完整句界切镜、实际 2+ 路 KPL 同场直播下的自动切镜与 HLS 实网双路校时端到端验收、有声耳听接缝验收、官方底图画中画合成、回看与导出/编辑器导入、虎牙/斗鱼/抖音登录 Cookie API 调用实测、更新检查后端及发布签名。

## 四平台 Cookie 作用域接线与单测闭环（2026-12-22 23:27）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-232644/` 与同名 `.zip`（`6.6 MB`），debug APK SHA256：`f6fe1290c5a3cf411d2bddd98ae6688959d45bf7d0fe2e029cd7bb67c9f9d899`；R8 未签名 release APK `2.6 MB`。
- **修复并接线**：`RoomResolver.kt` 将 `sessionCookieFor` 接入虎牙 / 斗鱼 / 抖音 / B 站全部 4 个官方 API `fetch()` 路径（白名单 + 回退公开请求 + 严禁泄露至 CDN）；`RootStageContainer.kt` `cookieProvider` 改为调用 `loginSheet.cookiesFor(source.platform)`；`RoomResolverCheck.kt` 新增 `checkScopedCookies()` 覆盖 4 平台白名单、CDN 阻断及 CRLF 注入用例，全部通过。
- **PLR110 实测**：`AudioCheck` **`PASS`**（`decode90sMs=2975`，锁后 `22–41 ms`，偏移 `-2465729..-2465742 us`，弱相关 `0` 锁）。
- **外部依赖/需人工条件才能继续验收的剩余项**：
  1. **移动端 ASR / 完整句界切镜**：需引入 `sherpa-onnx` Android arm64 原生库与 SenseVoice/Paraformer 离线模型。
  2. **真实 2+ 路 KPL 同场直播与 HLS 实网校时验收**：当前时段官方台为 `2018` 重播、`Gemini 葛大爷` 玩派对游戏（已准确隔离为 `非比赛`）。
  3. **有声耳听接缝验收**：本轮全程静音（`--ez silent_test true`），未验证实际扬声器电平与主观接缝听感。
  4. **四平台真实登录态实测**：当前测试机四平台均未登录，仅完成 Cookie 白名单与 CDN 隔离离线单测。
  5. **发布签名密钥、官方底图画中画合成、回看与导出/编辑器导入、更新检查后端**。

## Premiere XML 时间线导出器闭环（2026-12-22 23:31）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-233136/` 与同名 `.zip`（`6.6 MB`），debug APK SHA256：`ab168d2f414f8accde25597a417b71e9b257f6ad6292774802abcc93f6508efd`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **时间线导出器**：新增纯 Kotlin `engine/TimelineExporter.kt`（精确对照 `internal/media/premiere.go` 生成 Final Cut Pro 7 `xmeml version="5"`，含 XML 转义、视频镜头轨与双声道 `programme.wav` 音轨）；`RelayDirector.kt` 新增 `snapshotHistory()`；`RelayAndVadCheck.kt` 新增 `testTimelineExporter()` 并全部通过。
- **仍需外部资源/人工条件才能继续的阻塞项**：`sherpa-onnx` Android arm64 原生库与离线 ASR 模型（本地 `data/models/` 仅含桌面 Windows 侧车与 `model.int8.onnx`）、真实 2+ 路 KPL 同场直播与 HLS 实网双路校时验收、有声耳听接缝验收、四平台真实登录态实测、发布签名密钥、官方底图画中画合成与更新检查后端。

## 设置页 XML 导出入口真机闭环（2026-12-22 23:38）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261222-233726/` 与同名 `.zip`，debug APK SHA256：`633c27b2647aafc55a30d0852e9da1b476f69738c8b0e025dbf8515cfbf024a6`；`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过。
- **端到端接线**：`SettingsSheet.kt` 新增 `导出时间线 · XML` 行，`RootStageContainer.kt` 读取 `relayDirector.snapshotHistory()` 生成 `xmeml` 并通过 `Intent.ACTION_SEND`（`text/xml`）调用系统分享；无切镜记录时弹出 `暂无切镜记录`。PLR110 真机 `qa16_settings_export.png` 确认显示正常（冷启动 `343 ms`）。
- **本轮已达到纯本地/离线可推进的边界**。剩余项均依赖外部资源或现场条件：`sherpa-onnx` Android arm64 原生库与离线 ASR 模型、真实 2+ 路 KPL 同场直播与 HLS 实网校时验收、有声耳听接缝验收、四平台真实登录账号、发布签名密钥、官方底图画中画合成及更新检查后端。

## 最终 UI/UX 独立签收与静态规范审计（2026-12-22 23:40）

- **独立审查员 `d242e3a9-be5f-4850-88cb-1184a5917eae` 对 `qa13`–`qa16` 给出最终签收：`UI / UX / Motion Shell Scope: PASS — SIGN-OFF APPROVED`**。跨 `qa2`–`qa12` 的全部 P0/P1 视觉、对齐、对比度、不透明度、状态一致性、明暗双色、迷你播放器、横屏/PiP 及偏好拨盘问题均已在 PLR110 真机确认关闭。
- **静态 UI 卫生与文案审计**（全部 14 个 `ui/*.kt`）：`hardcoded_hex=0`、`emoji=0`、`pencil=0`，全应用可见固定中文合计 **282 字**（不含动态昵称、无障碍描述与日志；其中 `FloatingStageDock.kt` 4 字、`OnAirMorphPill.kt` 6 字、`RosterBottomSheet.kt` 21 字）。
- **外部阻塞项说明**：UI/UX/动效外壳已签收，完整桌面端全功能对标仍受限于外部条件（Android arm64 `sherpa-onnx` SDK/模型、真实 2+ 路 KPL 同场直播、有声耳听接缝验收、四平台登录账号、发布签名密钥、官方底图画中画合成与更新检查后端），暂不宣称全产品最终 Goal 完成。
- **最新交付物（含 `导出时间线 · XML >` 箭头收口）**：`dist/Intercut-Android-20261222-234337/` 与同名 `.zip`，debug APK SHA256：`77bccdc3179629eb164b0ccde54f4be9d5c4f0413b479c36237caaf65ce9b070`。

## 主播组对齐桌面端与官方 SVG / Lucide 图标统一（2026-12-23 00:07）

- **最新交付物（可编辑目录 + ZIP）**：`dist/Intercut-Android-20261223-000524/` 与 `dist/Intercut-Android-20261223-000524.zip`（`6.96 MB`），debug APK SHA256：`7364e7efd2d273429f4a3a854893a89bf7d9ebaa99c89ce942176e08a36fea32`。`bash android/check.sh --offline :app:assembleDebugAndroidTest :app:assembleRelease` 112 任务全部通过，静态审计 `files=15 hardcoded_hex=0 pencil=0 emoji=0`。
- **主播组数据模型与移动端交互改造（对齐 `internal/ui/shell/library.go`、`preferences.go`、`internal/config/config.go`）**：
  - `Roster.kt`：`CasterGroup` 新增按组独立 `preferences: Map<String, PreferenceWeight>`（JSON `"preferences"` 使用 `"less"`/`"more"`）；补齐 `nextGroupName`（`主播组 N`）、`validateGroupName`（空名/重名校验）、`upsertGroup`（去重与偏好清理）、`withGroupPreference`、`restoreGroup`（撤销防重名）。
  - 新增 `ui/GroupEditorSheet.kt`：不依赖正在播放，随时支持 1+ 成员新建/编辑、自动命名与重名校验、拇指友好的上下移排序（替代桌面端拖放）、`>= 2` 非官方成员时显示按组 `低/中/高` 拨盘、顶部明确 `TRASH` 删除按钮与 `6s` 撤销栏。
  - `LobbyView.kt`：顶栏右侧新增 `IconName.FOLDER_PLUS` 新建组按钮；分组卡显示 `● online/total`（如 `1/3`）并对长组名省略号截断；长按卡片进入编辑。
  - `RosterBottomSheet.kt`：`主播组` tab 常驻 `+ 新建组`（`stageIds.size >= 2` 时并列 `保存本场`）；组行显示 `online/total` 与 `IconName.SLIDERS` 编辑按钮（无铅笔）。
  - `RootStageContainer.kt`：维护 `activeGroupId`，加载/修改组内成员权重时读写对应分组独立 `preferences` 而非覆盖全局 `pref_$id`；删除组接入 `6s` Undo 与重名拦截。
- **官方 SVG 平台徽标与 Lucide 图标统一**：
  - 将仓库 `internal/ui/icons/{huya,douyu,douyin,bilibili}.svg` 1:1 转为 `res/drawable/ic_platform_{huya,douyu,douyin,bilibili}.xml`，`PlatformBadgePainter` 缓存矢量绘制（白底圆徽，抖音用 `#18181B` 深底）并在 `IntercutApp.onCreate()` 初始化，移除全部手绘假徽标。
  - `Icons.kt` 按 `internal/ui/icons/icons.go` 精确 Lucide 24×24 path data 重写 `REFRESH`（`refresh-cw`）、`TRASH`、`FOLDER_PLUS`、`SUN`、`MOON`、`LINK`、`SLIDERS`（`sliders-horizontal`），统一描边粗细。
- **PLR110 实机复测与独立签收（`d242e3a9-be5f-4850-88cb-1184a5917eae`）**：
  - 发现并修复 3 处细节：`GroupEditorSheet.MiniAvatarView` 与 `RosterBottomSheet.RosterAvatarView` 预留 `4.5dp` 边距消除徽标右下角裁切；勾选成员后自动清除 `"请至少选择一位主播"` 残留提示；`出场偏好` 行缩进对齐主播名（`44dp` → `46dp`）。
  - 冷重启验证通过（`qa19_persist_edit.png`：`Gemini 葛大爷 = 高`、`李知恩 = 中` 持久化保留）。
  - 独立视觉验收结论：**`PASS — SIGN-OFF APPROVED`**（无 P0/P1 阻塞项）。后续可选精修：浅色模式白底徽标加极浅描边、编辑卡片头像相对双行垂直居中。
- **说明**：真实 KPL 多路同场自动导播 / 移动端 ASR / 有声接缝验收按此前用户选择保持暂停。
