# Intercut Android

Android 12 及以上，当前构建面向 arm64-v8a。客户端只在本机播放。调试包使用包名 `com.azurenigmas.intercut.debug`，没有发布签名。

## 使用

点首页在线主播直接观看。点星标收藏。在舞台下方点加号加入其他在线主播，点本场成员切换。最多四个成员，旧路在候选流首帧准备期间继续播放。左滑移出，短时间内可以撤销。点画面显示播放、静音、刷新、切镜、小窗和横屏操作。收起舞台可继续听本场，点悬浮播放器右侧关闭本场。

单路使用实时档。多路可以选实时、12 秒、30 秒和 60 秒。数字表示提交候选所需的本地媒体缓冲量，带省略号表示仍在等待。实际直播延迟还包含平台和网络延迟。自动画质在 60 秒档请求中档，手动档位保持用户选择。内存上限或网络错误可能让切换失败，此时保留可用的旧路。

从其他应用分享直播间链接到 Intercut，确认后加入。开播检测使用公开接口。B 站在打开过账号页后，可将站内登录标记用于固定的本站播放接口，失败后回退到公开请求。其他平台当前按公开流处理。账号页的登录状态只反映本地标记。支持多配置的系统 WebView 分平台存放数据，旧版本注销仅清理对应站点可见的 Cookie。

## 端上处理

- 系统主播库来自 `internal/ui/shell/roster.example.json`，Gradle 在构建时同步。关闭界面后停止新的在线轮询。
- Media3 最多使用在播和预热两个解码器。每个队列以 Java 堆上限的八分之一和 48 MiB 中较小者为目标。按实际可播放缓冲量、首帧与就绪状态提交。
- `cmd/android-probe` 以 CGO 关闭的 Android/arm64 PIE 编译，随安装包提取到原生库目录。支持 `run`（同场分类）、`audio`（双路 GCC-PHAT 与 `StreamTracker` 漂移/跳变检测）及 `frame`（同场分类 + `internal/align.ReadLiveKPLClock` 粗时钟与翻秒边沿检测）。
- `media/FlvTap.kt` 与 `media/TsTap.kt` 分别对 FLV 与 HLS MPEG-TS 做零依赖音频旁路解复用（跨 `.ts` 分片共享 PTS 原点），经 `AnalysisDecoder` 重采样至 16 kHz 后喂入 `AudioTimeline` 与 `SpeechActivityTracker`（pre-AEC 能量、`56 ms` 双侧起音保护、`deadAir`）。
- PCM16 单双声道 44.1/48 kHz 使用 K 加权、100 ms 步长、900 ms 因果历史与 4 倍插值限峰（`PcmMaster.java`），切源时执行 `30 ms` 余弦/正弦防爆音渐变（`StageRenderersFactory.java`），并提供精确移植 `BlendLive` 的 `LiveCrossfader.java`。
- `engine/RelayDirector.kt` 基于世代绑定 `AlignedClockSnapshot`（`residualUs <= 33_333 us`）、双侧静音起音保护、偏好权重（持久化于 `SharedPreferences`）、60 s 曝光公平性与回切冷却进行自动导播判定；无锁或核验不足时保持当前路。
- 尚未接通：移动端 ASR / 完整句界切镜、实际 2+ 路 KPL 同场直播下的自动切镜与 HLS 实网双路校时端到端验收、有声耳听接缝验收、官方底图画中画合成、回看与导出/编辑器导入、更新检查后端及发布签名。

## 构建与复验

使用 JDK 17、Android SDK 36、Go 1.27.3 和 Git Bash。SDK 位置由本机环境或 `android/local.properties` 指定。项目不包含账号、签名密钥或本机 SDK 路径。

从源码根目录执行以下命令。首次运行需要 Gradle 和 Maven 依赖。房间解析独立检查还需本机包含 Kotlin 编译器及协程库的 Gradle 9 lib 目录，可通过 KOTLIN_LIB 指定。

```bash
bash android/check.sh :app:assembleRelease
python -X utf8 android/package-debug.py
```

手机联调只对测试用的 debug 安装启用静音启动参数。已选定测试设备、当前没有需要保留的播放会话时，可冷启动测试包。

```bash
adb shell am start -S -W -n com.azurenigmas.intercut.debug/com.azurenigmas.intercut.MainActivity --ez silent_test true
adb shell dumpsys gfxinfo com.azurenigmas.intercut.debug reset
# 完成一组手势后立即采集
adb shell dumpsys gfxinfo com.azurenigmas.intercut.debug framestats | python -X utf8 android/frame-stats.py
```

帧统计按 FrameCompleted 与 IntendedVsync 之差计算。原始缓冲只含最近一批帧。设备刷新率上限、实际帧间隔、系统卡顿计数和 8.3 ms 阈值分别记录。

## 设计依据

本地只读 DrKLO/Telegram 克隆提交 4a0740dc2a41e53bbb563eee9dafdcf3999bb8d7。对应源码包括 AnimatedFloat、SimpleActionBarMenuOverlay、BottomSheet、AndroidUtilities.setPreferredMaxRefreshRate 与 VideoPlayer 的音频渲染工厂。桌面操作与图标几何来自 internal/ui/shell/stage.go 和 internal/ui/icons/icons.go。详见[设计规范](android-design-system.md)。

## 验收边界

用 PLR110 做真机回归时，应分开检查冷启动、首次进场、拖动抽屉、快速切回、进入系统小窗和恢复横竖屏。单个场景达到 P95 目标不能代替全流程验收。静音测试仍执行解码与 PCM 处理，不验证耳听接缝和真实扬声器电平。

自动导播需在接入后同时满足以下条件。

1. 每一路具有连续 PTS、可回读媒体区间、独立画面与语音证据。换源、断流和换档重置对应时间轴。
2. 用桌面 internal/align 的时钟与音频相关算法完成候选校时，提交前复查双路残差和解码漂移。整秒 OCR 仅做粗定位。
3. Android 语音检测和转写需覆盖双侧原声及淡化窗口。核验不足时保持当前路。桌面的非 Windows VAD 入口目前只返回不支持。
4. 统一已听样本时钟，再接入 internal/director 的历史曝光、整句规划、偏好和回切保护。用连续混音输出做 30 ms 相关度自适应交叉淡化。
