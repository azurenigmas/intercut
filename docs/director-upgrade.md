# Intercut 导播升级实施定稿

2026-12-24，审核基线 `461af89`。本文定义 Pi DS 实施范围、接口和验收方法。实际交付、偏差和测试边界见[验收记录](director-validation.md)。评分参数是首版试验值，不能当作准确率或性能结论。

## 1. 最终裁决

保留五项交付。M1 用授权跨房弹幕峰辅助现有赛事能量曲线。M2 在可安全交接的完整语句之间识别观点对照和战术互补。M3 对已听断言的反向回应给予有限排序偏好。M4 解释每次决策，只为实际播出的内容建立去重索引。M5 按节目样本导出可编辑片段，同时提供命令行、离线 EDL 和审计。**没有可导出的高能候选就返回明确错误，不自动用最近一段顶替。** 普通回看仍用原入口。

交付限本机 Go 后端与现有工具。保持 `CGO_ENABLED=0`，不增加模型、依赖、网络请求、抓取或任何分发路径。虎牙、斗鱼、抖音、B 站直播范围不变。项目规则指定 MyGo beta.10（b2e5bae），实际 `go.mod` 和开发文档使用 beta.15。本轮保留当前依赖文件，不据此改写项目规则或批准界面开发。无官方依据的新交互、文案、图标、动效需另行确认。

### 对 Neon 方案的关键修正

| 原假设 | 实施裁决 |
| --- | --- |
| 在 plan 末尾登记事件，再由最近一段画面反查已听位置 | 先记录实际音频覆盖，按消费进度认证。取消的切点、只播一端和重看时跨两次拼出的反转都不能入索引。 |
| 增强后的赛事能量、聊天和共振可以重复加权，任意两项能证明反转 | 区分原始来源，先过文本反向与对象一致性检查，再看独立佐证。相邻聚类以节目时间为准，事件身份不依赖可变的类别或峰值桶。 |
| 小于换人罚分即可证明加分安全 | 直播二次选路与离线 DP 的计分不同。分层限额并比较真实胜出边、驻留和份额。 |
| 无候选自动导最近一段，短导出 trace 能通过整场审计 | 普通回看独立。短导出、全程回环、旧 trace 兼容性各自验收。 |
| 目录与 ZIP 同时原子发布，生成 XML 即可宣称兼容 | 两次发布之间存在失败窗口，必须测回滚。真实编辑器需要另验。 |

### 原始创意逐类取舍

| 提议 | 结论与依据 |
| --- | --- |
| 情绪蒙太奇、教练复盘、茶馆捧哏、主队或护眼人格 | 实施 M1–M3 的局部排序。保留 120 秒曝光差额和组内 0.5/1/2 权重，官方桥接不分摊。缺少阵营、局势和情绪标注，暂缓人格和自动降噪。 |
| 毒奶、回旋镖、沉默特写、争论连线 | 实施顺序接力和两句均已听的反转候选。沉默、叹气或另一房间大喊不能证明预测失败。不做击杀帧强切、字幕闪回、分屏或强制 A→B。 |
| 三路爆发、反应条、矩阵、虚拟演播室、0.8 秒连拍 | 保留官方主画面加当前主播裁剪的单路 PiP 与切源。输入是合成画面，多窗需额外同步解码，快切违反常规驻留和停顿要求。多路反应只作索引证据。 |
| J/L-Cut、HRTF、多人轻混、统一游戏底床 | 保留安全 J-Cut，默认提前量 200 ms，实际可为 0。离线 `computeAudioSeamSamples` 已读取前一刀的 `AudioTrailOutMs`，直播没有对应 L-Cut 策略。画先声后需另验口型、解码和接缝。AEC 只清理 16 kHz 分析副本，`slot.read` 读取各房原混音，多路相加会叠加官方声。 |
| 顶栏人头、经济、资源倒计时、BP 预测、发育闲聊、关键团避让、局间圆桌 | 现有 426×240 模板能识别部分场景，时钟 OCR 服务校时。没有赛事数值真值或可靠的阶段转换。先按版本标注正负样本，统计误入、误踢和失效时延。禁止把广告、黑屏、回放或结算自动提升为赛事资格。 |
| 换视角回跳、三连重放、闪白倒带、WSOLA 追帧、跳沉默、自动延迟、自由滑块 | 只交付已播节目的区间导出。保留 12/30/60 秒手动安全切档，单向设备时钟不回拨。没有整场分轨录像，不能重建未播视角。 |
| 波形时间轴、数字键强锁、Tab 否决、F9、预知热力条、彩色字幕、诊断提示 | 复用已有固定主播和诊断读接口。本轮无 UI 改动。整句结果可晚到，逐字时间信息不作为切点。保留可供以后绑定的查询和导出 API。 |
| 跨平台弹幕先知、热词、情绪 | 只处理授权本地 JSONL 和 `AddChat` 的计数。接收时间有抖动，消息峰不能确定比赛结果。无正文、用户画像、平台 WebSocket 或预测承诺。 |
| BO5 三分钟精华、Top 10、乐谱复现、剪映草稿、Premiere、FCPXML、DaVinci EDL | 做短窗节目导出、可选事件日志和本地录播全窗口索引。沿用 FCP7 XML、分段视频、连续 WAV、成片与 ZIP。暂缓整场录制、自动拼片、独立多轨、私有草稿、其他交换格式和无导入器的乐谱。不能保证跨机复现或编辑器导入。 |
| 重做校时、消噪、DP、媒体管线与母带 | 复用 `internal/align` 的 GCC-PHAT、漂移追踪、CUSUM、视觉边沿，`internal/asr` 的 PBFDAF（128 × 20，16 kHz 下 160 ms）、双讲保护、Farrow，`internal/director` 的 DAG 和滚动求解，压缩 TS 环、按需解码、NV12 呈现和有状态前瞻母带。没有依据承诺全链零拷贝、负载下降 80% 或 1 ms 全局最优。 |
| 1.5B 分类器、bge/MiniLM、DTLN-aec、SenseVoice 情绪 | 不接在线评分。新模型先交许可、资源体积、无模型回退和同语料消融，报告误切、漏检、ERLE、CPU、内存和延迟。情绪另做真实分析链标注试验。 |

本机五路录播各从 30 到 720 秒每隔 30 秒取 5 秒原混音。120/120 次服务返回独立 JSON 字段 `emotion=<|NEUTRAL|>`、`event=<|Speech|>`，无内联标签。`internal/asr/live_sherpa.go` 当前只取文本。该抽样未经真实 AEC 后 VAD 分句，不能推断模型能否区分笑声或欢呼。后续探测只记字段存在率、分布及人工标注混淆矩阵，不保存原始回复。

## 2. 先确定什么算播出

### 现有链路与不能放宽的条件

1. `internal/live/program.go:plan` 从可用 `speechView` 按当前 tracking 重投影源语段，过滤串音和官方复述。无官方时保留 `checkSharedOpenings`。三档基础前瞻 6/16/40 秒，扣除母带和队列后的可见上限约 8/24.5/52.5 秒。保留 12 秒档长驻留提前搜索。求解通常间隔 375 ms，预填时渲染推进 1 秒可提前重算。
2. `ScheduleLive` 产出 EDL，`LiveTurns` 重新枚举备选，`relayPath` 搜索多跳，仅把画面落点在未来 3 秒内的第一跳交给预热。固定主播单走 `handoff`。预览、后续跳和 `scheduleHistory` 都不能证明一句话已经听到。离线 DP 有软驻留代价，直播另有硬门槛。
3. 普通换人继续通过 `LiveCandidate`、`firstRelay`、`handoff`、`relaySeam`。保留驻留 5200/4600/4200 ms、回切加 2000 ms、残差与时钟漂移各不超 1/30 秒、原生保护 55 ms、起声保护 56 ms、有停顿图时预留 144 ms、首选提前 160 ms、`clearLead` 和 `pauseRisk <= 1`。找不到安全接缝就维持当前路。加分不能创造新边。
4. `splice` 在预热后复核版本、资格、可用视频、双侧保护、最新时钟和 `guardPass`。保留 `invalidateContent` 与 `sendPCM` 对在播和退场源的复核。固定、桥接、缺料、切档、校时、换画质、单双路切换保留各自原分支，不能借故障路径执行语义换人。

### 坐标与记录

统一用半开区间。样本均指单声道时间上的帧数，双声道交错数组长度才乘 2。

| 符号 | 单位、来源和用途 |
| --- | --- |
| N | 源原生 16 kHz 分析样本。保留 VAD 的精确 `nativeStart/nativeEnd` 与语句身份。现有 `SourceStart/End` 是截断的毫秒，若只剩毫秒，保守外扩结束端 15 个原生样本。 |
| A | 会话对齐 48 kHz 样本。用对应解码槽冻结的 `tracking.sessionSample(N)*3` 映射，起点向下、终点向上取整。逆向按 `sourceSample(A/3)*3` 得 48 kHz 源位置。TS 用源位置转 90 kHz tick 并带 ring epoch，沿用 `replaySource.snapshot`。 |
| O | 节目输出 48 kHz 样本。连续段内 `A = A0 + O - O0`。切档后 A 可跳跃或重复，O 仍按设备推进。导出、聚类和实际接力以 O 为准。时长换算用 `media.SamplesAt/SampleTime`。 |
| H | 当前有效输出代的已听上界，取受版本校验的 `Picture(position)` 进度与已送出 PCM 末端的较小值。静音用消费时钟模拟。画面可用上界另取 `replay.at`。墙钟仅供接收、超时与诊断。 |

`p.rendered` 可能仍在母带内，`p.emitted` 也可能仍在预读队列。`cut`、`commitSpan`、`CutNotice` 在渲染阶段产生。`Picture` 在取得有效帧之前已写 `heard`，只有拿到画面才调用 `addVisual`。PiP 的 main 可能是官方，摄像头也可能缺失。**禁止用画面来源、计划文本、单一 shift、最新命中 A 的场景或墙钟还原已听发言。**

在 `live` 新增由节目线程维护的音频区间表，随 Session 存活，不能在 `*p = programme{...}` 时丢失历史。每条保存 `runID, outputEpoch, continuityID, cutID, sourceKey, O0, O1, A0, clock, kind`。其中 `sourceKey` 关联源实例、资格代、lane epoch 和 tracking version，`clock` 只复制 at/offset/drift。资格代在每次 admission 分配时唯一，不用房间 ID 或 epoch 单独充当。用轻量失效令牌或代号，索引不得长期持有 source、lane、解码器或环。事件 ID 在会话内单调分配，外部用 runID 区分进程。

- `start` 用 `(p.emitted, at)` 开段。普通成功读取按 `(p.rendered,p.cursor,size)` 追加，相邻同映射合并。缺料补零、补偿斜坡和交叉淡化单列为不可认证区间。不得用累计 `missing` 猜缺口位置。
- `splice` 成功且完成可能的 `dropLookahead` 后，音频中心 `C=p.rendered+720`，画面中心 `V=C+n.videoAt-n.oldAt`。记录两侧 `(C,n.oldAt)` 与 `(C,n.newAt)`。排除 `[C-720,C+720)`，保留双侧来源供撤销检查。J-Cut 以 C 认音、V 认画。单路直看保留普通回看，不启用新接力和候选生成。
- 以连续成功读取且送出的区间和 H 相交。某句的完整 N 区间必须在同一有效来源、同一连续映射的纯音频范围内，投影后 `O_end <= H`。重叠一点、只播半句、碰到缺口或跨越不连续点都不计。语句键用 `sourceKey + N_start + N_end`，每次实际播放另带 `outputEpoch + O_start`。相同回调、相同 ASR 结果和重排不得重复入账。
- 例如，主播 A 的一句在节目第 10–13 秒播出，B 的回应在第 19–22 秒，画面一直为官方。H 到 21 秒仍无反转。若在 21 秒刷新并截掉 B 尾句，此次永不成立。完整播到 22 秒才能认证，导出还要等待画面和素材就绪。

### 失效和并发

| 场景 | 必须执行的动作 |
| --- | --- |
| 重排、取消、预热失败、落点晚到、复核失败 | 每次求解递增 planID，替换预览。解释随选中边进入 transition，取消即丢。不得写入已听表、索引或统计。切档请求尚未落地，原档继续运行。 |
| 正常换人、同源继续、长时间无新切镜 | 只要 A 连续，允许同一 continuityID 串起前后句。检测随已听进度推进，不挂在 `plan` 的成功分支。没有发生切镜也能记录同源反转。 |
| `delay`、`mode`、`retime`、`rendition`、`bridge`、`media-gap`、缺料或内容跳变 | 在真实边界断开语义连续性，重建映射，清空跨界待配对和未提交加分。60→30 通常向前跳过，12→60 通常回看更早内容，方向以实际 oldAt/newAt 为准。跳过的 A 不生成事件，重复段分别认证，不能把两次播放各取一句拼接。 |
| `dropLookahead` | 在 `p.emitted` 截去未发布尾部，含音频表、未发生的切点解释、预览和待认证语句。保留 [H,emitted) 已进设备队列部分，仍须等 H 追上。新边界重新开段。 |
| `RequestRefresh`、卡顿恢复、`resetOutput` | 立即冻结旧代。重启以有效已听基点截断音频表、PCM、未听切镜、监控末段和预览。新增 `replayHistory.truncateVisual(at)`，丢弃 start≥at 的场景，截断覆盖上限，标明新代首帧前空洞，不把旧画面延伸进空洞。输出代与连续段递增。已听且未撤销的历史保留，不能跨重启配对。重复 reset 允许同基点幂等。 |
| 源失去资格、超时、换房、移除、重连、版本变化 | 资格令牌随 `revokeLocked` 和 retire 立即失效，包括同 ID 旧实例。取消旧代候选、弹幕贡献和待配对。涉及失效资格的索引撤销，尚未获发布授权的高能导出不得继续。单纯 tracking 更新按冻结映射保留已听历史，版本跳变清理未听分析，禁止复用旧识别。重入须新许可。普通已听回看沿用原规则。 |
| 暂停、重复或迟到的时钟上报、退出 | 同代相同 H 不重复结算，较小值不能倒退，旧代回调拒收，禁止用墙钟补进度。关闭前按最后有效 H 收尾，不把已渲染尾部视作已听。新 Session 不从日志恢复可导出性。 |

现有桌面呈现循环检查 Generation 并在关闭旧 reader 后调用 `RestartOutput`。`cmd/intercut/main.go` 的 `runSilent/runHeadless` 目前没有同等重置逻辑。新增 `Session.PictureForGeneration(generation uint64, position time.Duration) (Presentation, bool)`，在写 heard 和画面前验证当前代，保留原调用兼容。三个呈现端显式传入其持有的代。静音端清旧 available/anchor 并从返回的 base 重新累计，设备端先停止并等待旧读取结束再创建新 decoder/player。在旧播放器退出读取且新代就绪前冻结认证，旧代检查与更新进度必须串行，不能只在 UI 回调中校验。同步期间忽略旧上报，避免重启后把废弃的预读量加到新 H。仅补呈现生命周期，不改 UI。

节目线程独占可变待确认状态。索引对外发布不可变深拷贝，短锁更新，查询不返回内部切片。保留 `presentMu → mu` 和现有 `mu → telemetryMu` 顺序。撤销路径只置失效令牌，节目线程收敛索引，查询及导出即时检查令牌。不可在上述锁内获取导出锁、遍历全量语料、写文件或运行 FFmpeg。独立快照各自释放锁，采集前后复核输出代和相关令牌。失效与最终发布以一次短临界区内的授权决定为界，授权前撤销则中止，授权后视作已交付快照，不追删用户文件。

## 3. M1–M3 评分和证据

### M1 授权跨房峰

- 保留 `BuildGameEnergyCurve`，在 `internal/director` 新增 `ChatPeak{TimelineMS int64, RoomCount, Messages int}`、`BuildGameEnergyCurveWithChat(原参数..., peaks []ChatPeak) GameEnergyCurve`。共用原实现，在原三角平滑前插入可选项。无有效峰时逐位等价，包括空窗、额外末桶和三位舍入。测试要有改动前固定输入输出，不能只比两个共用同一实现的包装函数。
- `live/chat.go` 继续使用接收相对现在 [-10,+1] 秒和相对 ring.Arrival [-10,+2] 秒两层检查。按可靠 tracking 入桶，2 秒一桶，两个相邻桶与之前 10 桶比较。每房门槛 `max(3,ceil(4*prior/10)+2)`，至少两房，故最低 6 条。保留每房每桶 256 条上限和非空消息 ID 去重。空 ID 无法证明唯一。新评分用的统计须按来源资格、版本隔离，换代清旧计数或过滤后重算，切勿用已经混合旧房间的 Messages。只计独立有效房间，同一平台同房去重，预热副本不计。旧 `ChatHighlights` 与 stats 格式兼容。
- 对已闭合峰 T 使用 `[T-2000,T+2000)`，与以 winStartMs 为原点的每个实际 1 秒桶及窗口取交。每峰对桶的贡献为 `min(.25,.10+.05*(rooms-2)+.01*min(10,messages-6))` 乘该峰覆盖该桶的秒数，多峰取最大，不叠加。再走原平滑和 clamp。无官方也允许上述增量。已过期或窗外数据不影响结果。峰快照按桶及输入修订复用，避免每条边持锁重扫。
- `turnQuality` 在 0.30、0.45 切换分段，EDL 的 `mpc-climax` 还需曲线 ≥0.55 且节点能量 ≥1.35。很小的增量也可能改变排序。保留**不含聊天的原始证据来源**。空曲线的 `ValueAt=0.35`、边缘 clamp、已叠加峰值和无官方时的共识曲线都不能再算独立证据。

### M2 战术接力

在 `director` 提供 `AnalyzeTacticalRelation(prev, next Segment) TacticalRelation`，返回 `Kind, Anchor, Redundancy, Bonus`。Kind 取 `neutral/redundant/contrast/complementary`。保留 `RedundancyScore` 原语义与阈值，分离计算原始二元组相似度。词表与分句特征每段算一次，关系在同次求解按语句对缓存。

1. 两段均为可用、干净闭合的二路发言，至少 4 个有效字符，非同主播，间隔 0–8000 ms，来句实际落在本次可见域。排除广告、官方串音、未知边界、未识别、桥接和重复。复读分 ≥0.42 时保留 DP 扣分、直播跳过。即便旧否定规则把复读分置零，原始二元组相似度 ≥0.72 也不给正奖励。
2. 对照要求同一具体战术对象和相反的明确判断，例如同一方同一波开团分别被评为赚、亏。仅共享“打野”、同属资源类、全句有“没”或“交了”均不足。最长短语优先，否定只作用于局部谓词，排除双否定、反问、条件、转述、对象冲突与混合极性。
3. 互补要求复读分 <0.35，有相同具体对象或明确指向同一动作的承接词，并新增至少一个相关概念。首版只取开团或技能→击杀或资源、击杀→推塔或兵线、资源→转线或视野。例为“下路团灭对方”接“下路趁机带兵线推高地”。宽泛同域、无关换话题不给分。
4. **接入点**。离线 MPC 在 `solveHorizonDP` 根边和后继边的原有合法性检查之后加分。组合节点取前节点最后和后节点最先完整原句，不能在多句拼接文本上做否定判断。根边无真实前句则不加。直播由 `relayPath` 对已过 `firstRelay/handoff` 的首跳及已过选缝的后继边评分，首跳用当前槽从本次实际入点至拟定音频中心前完整覆盖的最后一句，不能直接取全源最近结束句。后续跳仅参与预估。直播 `ScheduleLive` 继续产出原始 EDL 先验，不重复加 M2/M3，保留 `LiveTurns` 现有 +0.10 命中奖励。固定主播绕过正奖励。
5. **幅度裁决**。保留对照 +0.28、互补 +0.18 作为直接边奖励上限，反转最高 +0.35，三者取最大。直播每条路径累计新增奖励也封顶 0.35，状态另存已用额度，新增量只加一次，不乘时长，不再折进 `.55*to.Score`。离线每次前瞻求解 采用同一累计上限，DP 状态随胜出路径携带额度。保留原有比较和冷却，不声称全局最优。直播实际路径没有照搬离线 SwitchPenalty，不能靠大小比较证明公平。需要开关对照测试与实际胜出边记录。

### M3 反转候选

`director.MatchReversal(setup, payoff Segment, evidence Evidence) (Reversal, bool)` 为纯函数。返回两句键、对象类别、支持来源位图、分数和间隔。先做语义约束，再做独立佐证。称为反转候选，不声称核实赛果或主播意图。

- 两句均完整可用且有文本。断言至少 5 个有效字符，要求具体对象、明确预测和方向。首版支持存活↔死亡、拿到资源↔被抢、守住建筑↔被破、胜↔负的成对规则。例如“这条风暴龙王我们必拿”接“这条风暴龙王竟然被对面抢了”。同源或跨源均可，但跨源的“我们”不能直接认作同队，需要一致的显式主体或唯一资源和明确相反的归属。主体或指代不明返回 false。
- 固定 `payoff.StartMs-setup.EndMs ∈ [3000,25000]`，最终按 O 再验，必须同一连续段、同一局上下文。检测到赛局重置或已知回放、BP、结算边界就断开，无法确认上下文时不跨界配对。排除“如果、只要、除非、可能、不一定、求稳、太稳、能不能、他说”等条件、描述、转述和反问。词法先识别完整“不可能死”等强短语。单独“完了、没了、反打”、静默和高声压均不能代替相反结论。
- 基线缓存中 239794 ms 的“只要……就必死”与 250482 ms 的另一人“完了”落在时间窗内，不能配对。259890 ms 的“求稳了”不能命中“稳了”。605714 ms 的“随便打”所在段缺 CleanEnd。以上设为真实回归负例。
- 必须满足文本反转 R 和下节 Off、Peers、Chat 至少一项独立佐证。首版排序分 `min(1, .50 + .25*Off + .20*Peers + .20*Chat + .05*[间隔≤12秒])`，布尔项按 0/1 计算。分值不表示概率。多条可配时取分数最高、间隔最短、语句键最小者。任意两项组合会误收没有反转文本的高声压片。
- 实时只在 30/60 秒档为已有**完整已听**断言的潜在回应加 `.35*score`。只在首跳参与。响应只须是前瞻内合法候选，不能要求未来语句此时已听。独立维护最近已听断言，按结束点保留至少 25 秒的规划历史，事后确认另按第 4 节回补，不能依赖 `plan` 仅回看 15 秒的段集。切点取消或未听全即不计入反转。12 秒档、同主播不换人也可事后认证。离线只用已确定 EDL 前缀中完整断言给后续可见响应加分，最终索引按成品映射重算。

## 4. M4 已听索引、解释与去重

### 证据必须可追溯

在 `internal/director` 提供纯函数 `ClassifyHighlight(anchor Segment, evidence Evidence, pair *Reversal) (Candidate, bool)` 和排序、聚类函数。`Evidence` 保存 `OfficialBase, OfficialValid, ConsensusCount, ChatRooms, ChatMessages, HeardCue, Tags`，另保留各输入的时间范围及参与源代号供失效检查。实时适配层把 A 上的证据关联到 O 上的一次实际播放。离线适配层只传给定计划中可完整覆盖的锚句。不要从 `Plan.Reason` 反推证据。

| 证据位 | 首版准入条件 |
| --- | --- |
| Off（官方） | 同期有效官方源的未加弹幕曲线 ≥0.55，有实际 RMS 覆盖且确实走了官方分支。沿用原归一化，取显式相交的有效桶。没有官方包络、过期、无重叠或来源未知则缺失。 |
| Peers（二路共振） | 同一 3 秒窗内至少两个不同有效二路的独立声压上升。每路用同一分析版本此前 60 秒内最近至多 20 句可用 RMSdB 的中位数为基线，至少 5 句，当前高出 ≥4 dB。丢弃非有限值、广告、同房副本、被标记的串音和共同底声。无官方时要求已有独立发言证据，不把未做波形检查当作通过。 |
| Chat（弹幕） | M1 有效峰与该局部窗相交，且参与资格仍有效。相邻峰只计一次。 |
| Cue（已听关键词） | 完整已听的主播句含明确事件词，复用 `lexicalClimaxWeight >= .35`，排除条件、假设和否定事件。若同时用 Peers，排除该锚句所在房间后仍需两路。不满足则只保留 Peers，不能同时计 Cue。观点对照单独只作解释。 |

直播的 EnergyScore 含绝对 RMS 变换及文本加分，离线含按路归一化、语速和文本加分。不能把同一 EnergyScore、由它计算的无官方共识、同一聊天增强曲线和对应原始信号重复计票。Off 与 Peers 若仅为同一官方底声，不算两项。Off 对应的官方文字若被二路复述，先走原串音过滤。首版将 3 秒窗锚在已听语句中点前后各 1.5 秒，只取同一连续段内的相交部分。M3 规划时先按候选回应中点试算，确认时按实际已听映射重算。无逐字定位，不把句中点描述为击杀帧。M3 只检查回应局部窗，不能用整段 25 秒内任意一场峰补证。实时认证按固定会话整秒网格，在峰前 30 秒至局部窗末端的已知数据上计算未加聊天的官方曲线，取局部窗内最高有效桶。与每次 plan 的移动窗口分开。迟到佐证只更新对应记录，不追加同一播放事件。

**普通高能**要求有效已听二路锚句、至少两类独立证据，且包含 Off 或 Peers。排序分为 `min(1,.40*Off+.35*Peers+.25*Chat+.25*Cue)`，至少 0.60。反转走 M3 的专门门槛，R 必需，不再把 R 当 Cue 加分。单房高喊、单条强词、单独聊天、纯对照、仅官方桥接、空曲线中性先验均不能单独成片。无官方无弹幕时仍可由独立 Peers 与 Cue 支持。缺少依据允许零事件。以上均为启发式候选，不能解释为真实击杀、比赛胜负或情绪标签。

### 事件生命周期

1. **收集**。每推进约 200 ms 已听时间或分析修订时，增量扫描新闭合语句与受影响的区间。复用经串音标记的段快照，按语句键缓存证据，按连续段保留待结算项。覆盖排片早退、固定、驻留和无新切镜。只读已发布结果，不等 ASR。迟到结果最多回补 H 前 60 秒内仍能证明完整性的节目。旧分析版本或依赖不足则跳过。保留锚句所需的历史特征和已听断言，不能仅查询当前前瞻曲线。
2. **认证**。只有语句全程通过第 2 节，才把候选转成 `HighlightEvent`。完整反转还须断言和回应都确认，顺序一致，核心从断言开始至回应结束连续有效。未播出的候选不进入索引、日志、XML 或已听计数。候选与真实事件分别用不同的类型。
3. **去重**。先按实际播放键去重，再在同一连续段按峰值 O 升序、稳定键次序聚类。只与距簇首 ≤8 秒的事件合并，禁止按 `peak/8000` 分桶或相邻传递无限拉长。保留最完整的反转优先，其余按分数高、峰更早、键更小选代表。分数、峰、对象、两句范围必须来自同一代表，汇总标签不得抬分。迟到输入在有限窗口内按同顺序重算，已发布簇沿用原 ID，合并时保留最早 ID 并对其余发出 superseded。已导出代表冻结。跨切档重播同一来源原生语句或同一对时，保留不同 O 的播放记录，共用内容键，默认只推荐最新完整可用实例，同一内容已成功导出则不自动再选。身份无法核实就不跨版本合并。
4. **留存**。按 H 保留 120 秒元数据，最多 64 个簇，先移除过期再按最早峰淘汰。待配对、输入缓存、失效令牌、内容去重和导出状态均按使用期有界清理，释放大对象。已听但素材过期仍可供统计。日志明确区分撤销、合并、导出和自然过期，过期不抹掉历史发生数。ASR 重启、队列满时降级为原调度。
5. **查询**。新增 `Session.Highlights() []HighlightEvent`，按峰倒序返回深拷贝。字段用 `run_id,id,revision,kind,output_epoch,continuity_id,peak_sample,core_start_sample,core_end_sample,start_sample,end_sample,score,evidence_tags,casters,exported,exportable,unavailable_reason`，反转另含 `setup/payoff` 的 `caster,start_sample,end_sample`。kind 仅 `climax/boomerang`。所有 sample 都是绝对 O，A 只作带单位的辅助定位。Exportable 是资格、已听、PCM、画面、ring 覆盖预检，不保证随后 Snapshot 成功。导出时必须重新检查。

### 计划、提交、已听分开解释

保留 `cut.reason` 原值，包括 `mpc/start/delay/bridge/media-gap/mode/retime/rendition`，固定主播经 handoff 仍可能是 mpc。加 `cut_id,output_epoch,director_reason,evidence_tags,bonus`。原因取 `pinned/mpc-boomerang/mpc-contrast/mpc-complementary/mpc-climax/mpc-fairness/mpc-relay`，按实际首跳参与的最高奖励、已有可证条件、普通接力依次选择。mpc 未细分时用普通接力，非 mpc 原因沿用原值。不能复制 EDL 后续节点或虚构“因它才切”。保留原 `audio_sample,scene_sample,fade_samples,from_native,to_native,from_version,to_version,speech_guard_pass` 及其单位，后两个版本在接缝审计中仍指 lane epoch。start 没有双侧接缝。

`relayPreview` 重建切片时显式带首跳解释。`transition → splice → commitSpan/recordCut` 直接携带已选解释，不从易被重排的 preview 匹配。给 `ProgramSpan` 和 `CutNotice` 增加可比较的 `DirectorReason string, EvidenceMask uint32, CutID uint64`，保留原 Reason、JCut 和文本语义。拆分语句时不重复计刀。`ControlMonitor` 不复制历史、事件或原因数组，保留 `sameMonitor` 的 `slices.Equal`，不改默认诊断呈现。

H 越过音频中心且该切换未被截断时单发 `cut_heard`，关联 cut_id 和 heard_samples。需要完整接缝统计时等淡化结束。被截的预读仅保留原 cut 以供故障分析。实际“接力成功”还需两句完整认证，单凭 cut_heard 不得声称听到了回应。

事件流用 `event=highlight, op=create|update|superseded|revoke|exported|expire, run_id, id, revision, heard_samples` 和脱敏事件字段。首次发出 `event=highlight_protocol,version=1,run_id`，使零候选与旧 trace 可区分。每个逻辑变化只发一次，修订严格递增，同一 H、相同快照和值不变的查询不发。trace 与独立日志复用同一记录。结束输出 `highlight_summary`，含 `candidate_count,merged_count,reversal_count,revoked_count,exported_count,dropped_count`。候选按不同实际播放键计数，合并数按不同候选并入既有簇的次数计，不能把 stats 中重复快照求和。

## 5. M5 节目区间、工程和发布

### API 与选片

以下为 `live.Session` 方法。普通调用不允许从外部传入自称高能的元数据。所有路径共用私有的区间快照和渲染实现，每次请求只在最外层 `replayMu.TryLock()` 一次。

```go
ExportReplay(ctx context.Context, duration time.Duration, directory string) error
ExportReplayRange(ctx context.Context, startHeard, endHeard int64, directory string) error
ExportLatestHighlight(ctx context.Context, directory string) (HighlightExportResult, error)
```

- 保持原 `ExportReplay` 的 1–60 秒和从最新可用端点向前取整帧行为。Range 严格校验 `0 <= start < end`、跨度 48000–2880000 样本，不悄悄移到最新。普通导出保留原清单与无标记 XML。Result 含 `ID, Kind, Score, StartSample, EndSample, Frames, Directory`，写入成功后才返回实际值。
- Latest 在最近已听 60 秒内选未导出、未撤销、完整可用的候选，按 score 降序、peak_sample 降序、ID 升序。先冻结 ID、revision 和内容键，成功发布后才标记 exported。并发返回 busy。某个候选素材淘汰或范围不完整可试下一条，取消、写入失败、目标冲突或编码错误立即返回。候选为零用 `ErrNoHighlight`，有记录但均不可用用 `ErrHighlightUnavailable` 并附原因。二者均不产生目录或 ZIP。禁止退成 recent，也不回退到已导出的另一播放实例。
- 普通高能希望取峰前 12 秒、后 8 秒，至少包含完整锚句。反转取断言前 2 秒至回应后 3 秒。先确定不可切掉的核心，再填前后余量。目标上限 45 秒，核心超限则不自动选。只可缩减上下文，禁止越过连续段边界、失效来源或音画空洞。未达到核心结束点须等待认证，不能截短响应。核心放不下 1 秒以上的完整帧区间则跳过。
- 实际下界至少为 `max(0,H-60*48000,pcm.First(),首个有效画面起点)`，上界为 `min(H,replay.at,pcm.End())`。对每一段验证覆盖，不只看首尾。使用 `pcm.Read` 拷贝连续节目声，`replay.mu` 只保护场景快照。TS 环目标 120 秒，默认每路容量 128 MiB，PCM 保留 65 秒，视觉历史约 60 秒。高码率、GOP、切档和重连都可令可用窗口更短。分别对主画面和实际存在的摄像头按 `mediaOffset`、冻结 tracking 与原 epoch 调用 `Ring.Snapshot`，全成功后再编码。不能借新 epoch 或当前 PiP 布局补旧画面。
- `replaySource` 和音频覆盖段补充资格代号。高能片校验整段音频、淡化两侧、主画面、摄像头与事件佐证的资格。复制快照后和最终发布前检查相关撤销、事件修订与截断。重启只要证明已冻结区间完整保留即可继续，否则失败。与本次片段无关的正常环淘汰不应使已钉住的 TS 失效。只保留实际已送出并记录过的画面映射，不承诺还原每个呈现丢帧。

### 帧及标记合约

1. 取原配置的默认值与检查，fps 为 1–120 的整数。Range 取 `F=floor((end-start)*fps/48000)`，`span=floor(F*48000/fps)`，固定 end，实际 S=end-span。原 duration API 直接按 duration 算 F，不要把已取整的 span 再算一次 F。高能可在有效上下文内调整整帧区间以包全核心，仍须 `S<=coreStart<coreEnd<=S+span`。不满足就换候选。用同一 F 贯穿所有步骤。
2. 复用现有累计边界取最近帧、忽略零帧镜头的逻辑。要求镜头从 0 连续覆盖到 F，无空洞或重叠，`len(PCM)==2*span`。视频分段按实际场景变更，切镜解释按音频切换记录，二者不强求一一对应。继续核对编码后帧数、AAC 真峰值和 WAV 帧数，禁止每段单独编码后拼接音频。
3. `media.ReplayBundle` 增加 `Meta *ReplayExportMeta` 和 `Markers []ReplayMarker`，媒体层使用纯数据，不导入 live。可加发布授权回调或把暂存与发布拆为两个私有步骤。保留 `timeline.json` 的 `fps,frames,audio,shots` 及旧 shot 字段。新增可省略的 `export_meta{mode,highlight_id,kind,score,evidence_tags,start_sample,end_sample}` 和 `markers[{id,kind,in_frame,out_frame,director_reason,evidence_tags}]`。mode 取 highlight，kind 细分。只在明确授权时加有界摘要。
4. 标记时间相对实际 S。完整落入的锚句或 setup、payoff 分别取 `in=floor((a-S)*fps/48000)`、`out=ceil((b-S)*fps/48000)`，限制 `0<=in<out<=F`。片内已听切点 `S<=C<S+span` 用一帧，尾端恰等于右界不入选。按 in、kind、id 稳定排序，按事件与角色去重，同帧不同角色允许共存。反转不能缺任一角色。
5. `premiere.xml` 仍为 DOCTYPE xmeml、version 5。给 `premiereSequence` 增加直接子元素 `marker`，由同一列表写 name、comment、in、out。名称、注释只用稳定代码、ID 与数值，使用 encoding/xml 转义。不改 sequence duration/rate、单视频轨、双声道 WAV 的两条引用、clipitem 的边界和指向最终目录的 file URL。禁止写 staging 路径。移动或解压到别处可能需要重连素材，XML 可解析不能代替实际导入验收。
6. 延续 `media.WriteReplay` 的双目标冲突检查、同盘临时目录、生成并校验、`zipReplay`、先目录后 ZIP 的两次 Rename。两个路径不能一次原子提交。发布前复查目标与取消状态，避免覆盖并发创建的目标。第二步失败回滚本次目录，回滚失败合并报告错误和残留位置，不删除既有文件。ZIP 根内文件集合和内容逐字节等同目录，含 `programme.mp4`、`programme.wav`、`timeline.json`、`premiere.xml`、`media/0001.mp4` 等，无临时 TS、concat、日志或额外目录层。

## 6. 命令行、隐私、离线与审计

### 实时入口

- `cmd/intercut` 新增 `-highlight-log <jsonl>`、`-export-highlight <新目录>`、`-highlight-include-text`。前两者也触发 headless，沿用隐藏解析窗口关闭处理。导出两种模式互斥，与查房等无关模式拒绝混用。摘要开关须显式指定日志或高能导出目的地。开始前校验路径不得与 trace、派生 .f32le、目录或 ZIP 冲突，独立日志使用新文件，创建和写入错误可见。
- 普通 `-export-replay` 保留默认 15 秒，`-clip-at=0` 取长度加 2 秒。高能模式 `-clip-at` 指节目已听触发位置，0 默认 60 秒，负数无效。显式 `-clip-length` 与高能模式互斥，用 `flag.Visit` 区分默认值。到达触发位置后取一次一致快照，先让节目线程结算至当前有效 H，超时或取消返回错误，不等待未来某次高能。保留有界等待、后台单任务、结果通道、退出和清理。日志独用不得提前退出。
- `exportAt` 完成会调用 Quit，`driveReplay` 也有终止计时。短导出验证与全程 strict 审计必须分开。退出时等结果和日志关闭，不能因 context 被取消吞掉原错误。调试带导出并发时用会话集成测试让播放继续到预定结束，检查编码期间进度、心跳和缺料。
- 弹幕只从通过授权的 `ReadChat` 或 `AddChat` 接收。冷启动前一次性管入旧 JSONL 常会因尚无可靠时钟或超时被拒。正例使用已锁定时钟的受控测试，按运行时接收时间注入，不伪造生产事件。

### 隐私与资源

默认不创建高能日志。新增持久字段仅允许会话内匿名编号、采样位置、枚举、分数和数量。只在内部关联真实 caster ID、资格和原生键。禁止将弹幕 ID、正文、账号、URL、Cookie、原始 JSON、识别全文或任意错误原文写入新增元数据。仅显式 `-highlight-include-text` 可把已认证语句的清理后摘要写到独立日志或高能 timeline，每句至多 48 个 Unicode 字符，剔除控制符、链接、账号和凭据，无法确认则省略。XML、review、trace 新事件、默认控制台均不含摘要。

既有 `-trace` 的 utterance 含完整 segment，回环另写节目 PCM。既有离线 segments、EDL preview 和控制台可能含文本，旧回看 shot 含源 ID，XML 有本机路径，音视频本身可识别。这些不是匿名产物。新日志不能通过转存整条 trace、ProgramSpan 或 Segment 实现。保持旧格式兼容，不为高能导出隐式开启 trace。新增日志走有界队列、单写入者，在锁外编码，关闭排空。拥塞不阻塞混音，记录丢失计数和错误并让显式日志任务或审计报不完整。原 `Session.event` 同步写 trace，不能据此承诺零开销。避免同一 writer 上出现两个无共同锁的编码器。

### 离线 EDL

`cmd/intercut-offline` 仍由 `runOrLoadAlignment/runOrLoadSegments` 准备数据，实际窗口按 `plan.WindowStartMs/WindowEndMs`（可能非零）限制。缓存可比窗口宽。保留 greedy 的排片和 nil MPCStats。MPC 启用 M2/M3，沿用现有曲线，不伪造弹幕。schema 6 缓存没有曲线来源和原始包络，不能凭存在官方配置推断每个桶有官方证据。新生成缓存可附加可选的来源和覆盖掩码，旧缓存缺失时只用可复算的独立证据，标注缺失，不能强行令 Off 为真或使缓存不可读。

- 在最终合并、桥接、J-Cut 分配后重算接力和反转。用 `media.ComputeRenderedAudioSeams` 对齐真实淡化窗口，在 `internal/media` 增加只读投影助手，复用包内 `computeCutFrameSpans/computeAudioSeamSamples` 给出各段节目样本、对应对齐时间与完整可听范围，含首末段和单刀。不要复制取整算法或靠 `buildCutPreviews` 的 200 ms 文本相交启发式。使用 FFmpeg loudnorm 路径时按该模式实际切片边界另算，无法验证时明确标为计划估计，不套用前瞻母带 J/L 偏移。
- 仅对最终 EDL 覆盖的完整语句做计划索引。全源未选语句可作背景佐证，不能充当断言或回应。保留 `generated_at,scheduler,lookahead_sec,mpc_stats,plan,summary,preview`。新增 `highlights`，每项 `basis=planned_edl`、相对序列起点的样本范围、对应赛内毫秒、kind、score、tags 与两句位置。不得宣称现场已听、可直播导出。全窗口聚类，不套直播 64 条或 120 秒上限。新增 `mpc_stats.contrast_relays/complementary_relays/boomerang_payoffs` 只数保留下来的关系，不能统计 DP 搜过的边或滚动重解次数。两种 scheduler 均能输出索引和无文本 Top 5 摘要，`-render=false` 也要可用。
- `auditPlanAgainstSegments` 保留全源可听段审计，包括广告、官方和桥接。记录 midCutIns、midCutOuts、fadeOverlaps。素材不足、未生成 EDL 或仅输出提示不能算成功。对同输入比较排除生成时间和耗时字段后的结构，输出稳定排序。

### review 合约

`cmd/intercut-review` 兼容旧 trace，保留旧 `reason=="mpc"` 及 `scene_sample>audio_sample` 统计。新增 `cut_reasons` 按已提交 cut 的 director_reason 统计，缺省回落原 reason。另列 `heard_cut_reasons` 按有效 cut_heard 去重，旧 trace 标注不可用。新增 `highlights_detected` 为唯一确认簇数，`highlights_deduplicated` 为去重合并掉的不同候选数，`boomerang_candidates` 为确认过两句的不同反转键数。撤销、合并、导出分列，另列最终有效数。按 run_id、id、revision 归并，重复、旧修订与 stats 快照不能多计。摘要提供候选数、不同反转键数和跨簇合并数，审计核对可重建的计数。缺少新事件的旧 trace 可读，新协议中的未知引用、核心超出已听边界、缺失摘要或日志丢失应报告失败。

保留 `-strict` 全部原失败条件。`overlap` 的半宽 240 个 16 kHz 原生样本等于 720 个 48 kHz 节目样本，均为 15 ms。如读取 `fade_samples`，半宽按 `ceil(fade_samples/6)` 换算，旧 trace 缺字段时沿用 240。审计测试覆盖恰贴边及向内 1 个原生样本。现有 no-official 分支提前返回，仅检查相应降级条件和 PCM 等已有失败项，新增事件一致性必须在提前返回之前检查。短导出不走全时长门槛，另验产物。

## 7. 并行实施与合入验收

先冻结 `Evidence/Relation/Reversal`、音频区间和失效令牌、事件 JSON、导出方法及媒体 DTO。数据依赖为 director 纯计算，live 做时钟与资格适配，media 只读媒体 DTO，cmd 负责组合。禁止反向引入 live。各组先用固定样本和接口测试并行，再串联，不得交付只有类型、预览或人工注入事件的实现。

| 工作包 | 主责与交接 |
| --- | --- |
| A 评分 | `internal/director` 的 M1、M2、M3 和 M4 纯函数、离线 DP 与统计。交付正负样例、逐位基线、奖励上限和消融开关（内部测试用）。 |
| B 播出 | `internal/live` 除 replay.go 外的节目循环、chat、relay、监控、重置、资格和索引。定义查询、日志记录、切镜解释、代号和导出授权。向 C 提供一致快照和成功回执接口，向 D 提供带版本的呈现调用。 |
| C 回看 | `internal/live/replay.go` 及 `internal/media` 的投影助手、Range、Latest、画面截断、元数据、XML、发布和故障注入测试。与 B 约定 reset 调用点，C 不改节目循环。 |
| D 工具 | `cmd/intercut` 的无界面生命周期和参数、桌面已有呈现调用的版本传递，`cmd/intercut-offline` 的 EDL、`cmd/intercut-review` 的兼容审计。补使用与验证文档，负责集成测试。 |

不改 `go.mod/go.sum`、基础对齐、消噪、内容识别阈值、账号、平台适配、母带算法或桌面 UI。遇到回归先定位触发的新增信号并降权或收紧触发条件，不许通过削弱切点保护、审计门槛或更换录播样本过关。

### 必测行为

| 范围 | 可判定的通过条件 |
| --- | --- |
| M1 | 无峰、无效峰与原曲线逐位相同。验证单房拒绝、两房各 3 条的冷基线、重复 ID、过期和未来时间、非整秒窗口、跨桶峰只取最大、换资格无污染、无官方分支。聊天单独生成高能数为 0。 |
| M2/M3 | 对照、互补、反转各有至少一例能改变合法近分边胜者，逐项关掉奖励恢复原选择。至少覆盖同义复读、不同对象、否定嵌套、条件、转述、反问、串音、缺尾、单信号和上述录播负例，误加分和误入索引均为 0。窗口边界 2999/3000/25000/25001 ms 成对测。再用无停顿、冷却、固定、预热失败与过期时钟证明高分不能越门。 |
| M4 | 同一输入重排及重复上报各 100 次，只有一个 create。7999/8001 ms 跨桶峰可合并，0/8/16 秒不连成一个无限簇。验证迟到补录、同源不切镜、J-Cut、官方主画面、无摄像头、切档回跳与跳过、校时、撤销重入、换档、补零、drop、重启及重复 reset。任何一端未完整已听时反转数为 0。查询副本不可篡改内部，重放日志统计相同。 |
| M5 | 1/60 秒、非整帧、24/30/59/60 fps、超范围、PCM 空洞、TS 淘汰、摄像头失效、导出中撤销、并发、超时、已有目录或 ZIP、第二次发布失败与重试。成功时帧数一致、WAV 采样帧数等于 span、AAC 真峰值不越配置上限、所有标记合法且 JSON/XML 一致、ZIP 与目录逐文件同内容。失败不误标已导出。 |
| 工具与隐私 | 真正走参数解析、已听认证、FFmpeg 和 review。确定性正例用带原生时钟、可解码 TS、节目 PCM、受控识别输入的测试会话，不可直接塞最终高能对象。另测无事件返回非零且两目标不存在、原 recent 正常、参数冲突、日志写失败、旧 trace 和旧 schema 6、greedy、非零起点、被桥接或未入 EDL 的反转。用唯一文本哨兵扫描新增字段，默认泄露为 0。 |
| 性能 | 同机同输入按三档、4/8 路各做开关对照，至少 5 轮，记录 plan 与索引更新 p50/p95、分配、峰值堆、协程、队列丢失、心跳与缺料。持续运行超过 3 个留存周期，索引 ≤64 簇，不保留过期媒体，无持续增长的工作线程。常规回环丢日志、额外缺料均为 0。不把 0.5 ms、2 MB、零额外协程或零时延当已证事实。 |

### 录播对照

以下仅为变更前 `TestRecordedRelay` 的一次对照，使用 773000 ms、419 段、官方与四位二路的本地转写缓存。该测试的时钟、解码槽和环是夹具，不能代替真实播放。用同一缓存重新跑，四名二路都要出现且每个二路镜头至少含一句完整发言。

| 档位 | 原 cuts / single | 原驻留 p50 / p95 / max（ms） | 原测试最低 cuts / single | 原测试上限 p95 / max（ms） |
| --- | --- | --- | --- | --- |
| 12 s | 45 / 16 | 13170 / 52009 / 57961 | 40 / 13 | 55000 / 62000 |
| 30 s | 62 / 33 | 9751 / 29545 / 37792 | 55 / 25 | 40000 / 45000 |
| 60 s | 65 / 39 | 9952 / 22656 / 37792 | 60 / 32 | 28000 / 40000 |

保留原测试硬门槛。切镜数与基线相差超过 15% 或任一二路实际时长占比与同输入关闭新增奖励时相差超过 5 个百分点，须给出逐刀解释并复核后再合入。分别报告各关系的可选、选中、完整听到和入索引数量，抽查全部真实反转和每类最多 20 条其余候选。无真实正例就明确样本不足，不能用合成通过率宣称线上准确率。

### 静音验收命令

从仓库根目录用 Git Bash 执行。下列为实现后的验收步骤，运行前准备可用的本地素材、sidecar、FFmpeg 与 ffprobe。用新输出路径，避免覆盖已有片段。跳过、无测试匹配和缺素材单列。

```bash
export CGO_ENABLED=0 GOWORK=off
bash scripts/check.sh
git diff --exit-code HEAD -- go.mod go.sum
go test -count=1 -v -run 'TestFault|TestTier|TestRetime|TestRapidCut|TestReturnCooldown|TestReset|TestRelaySeam|TestDriftingStereo|TestComputeRenderedAudioSeams' ./internal/live ./internal/media
go test -count=1 -v ./internal/director ./internal/live ./internal/media ./cmd/intercut ./cmd/intercut-review ./cmd/intercut-offline
INTERCUT_RUN_SAMPLES=1 go test -count=1 -v -run '^TestRecordedRelay$' ./internal/live
bash scripts/replay.sh -silent
bash scripts/replay.sh -silent -no-official -replay-duration=90s
```

有同步语料时设置 `INTERCUT_RELAY_CORPUS` 指向含 .case、.aligned、.probs、.audit、.sil 的目录，分离 PCM 另设 `INTERCUT_RELAY_PCM`。可用本次完整 trace 设置 `INTERCUT_RELAY_LATENCY_TRACE`。运行 `go test -count=1 -v -run '^TestRelayCorpus$' ./internal/live`，要求 late=0、ten70=0，轮换起始路可另设 `INTERCUT_ROTATE_START=1`。仅设置 RUN_SAMPLES 不会启用该测试。

全程回环脚本自带 strict。需完成 60→30→12→60，运行 ≥239000 ms、已听 ≥160 秒、心跳最大间隔在 (0,1800) ms，初始偏移、断流、内容前跳、长发言后继续识别及 MPC 均按原门禁通过。缺料、未审计、切入切出打断、淡化重叠和静音 WASAPI 匹配均为 0，呈现帧 >100，时间轴 p95 ≤1000/30 ms，节目响度 [-15,-13] LUFS、真峰值 ≤−1 dBTP。无官方回环另验二路锚点、已听 ≥15 秒、帧 >100、无缺料、有识别。保持 UI 的 `TestDesignBoundaries`、`TestMonitorInvalidation` 通过。

```bash
mkdir -p data/output
out=$(mktemp -d data/output/director-check-XXXXXX) || exit 1
go run ./cmd/intercut-offline -config configs/kpl.samples.json -out-dir "$out/offline" -render=false
go run ./cmd/intercut -config configs/kpl.samples.json -replay -silent -export-replay "$out/recent" -clip-length 20s -clip-at 50s
go run ./cmd/intercut -config configs/kpl.samples.json -replay -silent -highlight-log "$out/events.jsonl" -export-highlight "$out/highlight" -clip-at 90s
```

同目录再跑离线命令验证缓存复用，另跑 `-scheduler greedy` 并分别保留 EDL 对照。离线审计三项须为 0。高能命令依赖当时真实输入，有事件时检查交付，有证据不足时检查明确错误和零产物，不能把任意非零退出算通过。必须另有确定性正例走完整成功路径。打包内容只对本地导出校验，四平台同场、设备有声回环及真实编辑器导入均另行验收。
