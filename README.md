<p align="center">
  <img src="resources/icon.png" alt="Intercut" width="80" height="80">
</p>

<h1 align="center">Intercut</h1>

<p align="center">
  Windows 本地多路赛事解说智能导播播放器
</p>

<p align="center">
  <a href="https://github.com/azurenigmas/intercut/actions/workflows/ci.yml"><img src="https://github.com/azurenigmas/intercut/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <img src="https://img.shields.io/badge/Go-1.27.3-00ADD8?logo=go&logoColor=white" alt="Go 1.27.3">
  <img src="https://img.shields.io/badge/Platform-Windows%20x64-0078D6" alt="Windows x64">
  <img src="https://img.shields.io/badge/CGO-disabled-4c1" alt="CGO Disabled">
  <a href="LICENSE"><img src="https://img.shields.io/badge/License-MIT-blue.svg" alt="MIT License"></a>
</p>

---

Intercut 把同一场 KPL 比赛的多路二路解说直播拉取到本机，完成时间轴对齐、比赛画面核验、语音切句排片与动态响度母带处理，实时合成一路连续流畅的“你一句我一句”观赛流。支持**虎牙、斗鱼、抖音、B 站直播**，全部拉流、计算、播放与导出均严格在本地完成，不包含公开转播或推流分发功能。

## 核心能力

- **单路直看与多路自动导播**：单路时直接低延迟跟随直播进度；两路及以上通过比赛画面核验后，按 12 / 30 / 60 秒延迟档位自动寻找双侧安全停顿并平滑切镜。
- **比赛时间轴对齐与画面核验**：结合 KPL 顶栏时钟 OCR + 边沿精校对齐跨平台时差；读取腾讯公开赛程与低分辨率转播画面特征，自动隔离非比赛画面与重播。
- **零爆音流式音频母带**：纯 Go 实现 ITU-R BS.1770 K 加权前瞻响度归一、30 ms 相关度自适应交叉淡化与 4x 过采样真峰值限幅（≤ -1.0 dBTP），经 WASAPI 直出。
- **画中画与回看导出**：支持以官方比赛画面为主屏叠加当前解说摄像头；随时导出最近 1–60 秒回看，交付成品 MP4、分段视频、连续 48 kHz WAV 及 Premiere / 剪映时间线工程。
- **纯 Go 零 CGO 桌面端**：基于 [MyGo](https://github.com/egoist/mygo) 原生桌面 UI，全程 `CGO_ENABLED=0` 构建，外部依赖仅调用 FFmpeg 与轻量化本地侧车（`sherpa-onnx` / ONNX Runtime）。

## 处理流水线

```mermaid
flowchart LR
    A["多平台直播间<br/>虎牙 / 斗鱼 / 抖音 / B站"] --> B["platform & ingest<br/>流解析 + 压缩态 MPEG-TS 环"]
    B --> C["content & align<br/>赛程/画面核验 + KPL 时钟对齐"]
    C --> D["asr & director<br/>参考声抑制 + VAD/ASR + 多轮排片"]
    D --> E["live & media<br/>样本时钟调度 + 流式响度母带"]
    E --> F["MyGo Native UI<br/>YUV 直出 / WASAPI / 画中画"]
    E --> G["回看导出<br/>MP4 + 分段 + WAV + FCP7 XML"]
```

## 从源码启动

环境要求：Windows x64、Git Bash、Go 1.27.3、Python 3，以及 PATH 中的 `ffmpeg`、`ffprobe`。

```sh
# 1. 生成 Windows 图标与版本资源
python scripts/gen-winres.py

# 2. 启动桌面客户端（试运行可加 -silent 禁用声音设备输出）
CGO_ENABLED=0 go run ./cmd/intercut

# 3. 运行与 CI 一致的完整检查（gofmt / go mod / build / vet / test）
bash scripts/check.sh
```

首次启动会自动进入交互式观赛指南，进入舞台后按 `Ctrl+B` 打开导播舱添加直播间。多路语音分析与人脸画中画需按[开发与验证](docs/development.md#语音和画中画资源)在本地放置对应模型与侧车运行库。

个人工作区默认保存到 `configs/workspace.local.json`，自定义主播库使用 `configs/roster.local.json`，平台账号会话与登录标记均保存在本机。

## 项目结构

| 目录 | 职责 |
| --- | --- |
| `cmd/intercut` | MyGo 原生桌面客户端入口 |
| `cmd/intercut-offline` | 离线多源录播对齐、排片与自动混剪 CLI |
| `cmd/intercut-review` | 实时静音回环跟踪与接缝指标审计 CLI |
| `internal/config` | 工作区、主播库、分组与出场偏好的本地 JSON 持久化 |
| `internal/platform` | 四平台直播间规范化、公开开播检测与多层流解析链 |
| `internal/ingest` | 压缩态 MPEG-TS 环形缓冲与按 PTS 按需解码 |
| `internal/content` / `internal/kpl` | KPL 转播画面识别、双侧选手栏布局校验与公开赛程缓存 |
| `internal/align` | KPL 顶栏时钟 OCR、RANSAC 粗对齐与 15 fps 翻秒边沿精校 |
| `internal/asr` / `internal/ort` | 参考声回声消除、Silero/TEN VAD、SenseVoice 侧车封装 |
| `internal/director` | 语段构建、滚动前瞻排片调度器与出场偏好均衡 |
| `internal/live` | 流式对齐与多轮导播调度、延迟切档、可听样本时钟与状态机 |
| `internal/media` / `internal/pip` | 流式响度母带、回看工程导出与摄像头人脸画中画合成 |
| `internal/ui` | 首页、指南、导播舱、舞台全屏、主题与动效层 |
| `configs/` | 示例预设配置 |
| `resources/` | 应用图标资源 |
| `scripts/` | 校验脚本、资源生成、侧车构建与离线评估工具 |
| `website/` | 静态项目介绍页（通过 GitHub Pages 自动部署） |

## 文档

| 文档 | 内容 |
| --- | --- |
| [桌面观赛指南](docs/usage.md) | 单路/多路导播、画质与延迟、平台账号、主播库与快捷键 |
| [开发与验证](docs/development.md) | 模型与侧车准备、离线混剪、静音回环、回看与弹幕接口 |
| [技术架构](ARCHITECTURE.md) | 总体数据流、导播前瞻策略、音频母带约束与画面核验设计 |
| [参与开发](CONTRIBUTING.md) | 代码约束与本地验证 |

## 声明与协议

- 直播间仅在后台查询[腾讯赛事数据中心](https://pvp.qq.com/matchdata/schedule.html)的公开赛程目录以辅助比赛核验，不上传画面、声音或房间信息。
- 项目仅面向本机个人观赛与学习研究。本项目基于 [MIT License](LICENSE) 开源。
