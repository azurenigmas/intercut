package asr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/azurenigmas/intercut/internal/director"
)

// SidecarConfig configures the external sherpa-onnx Silero VAD + SenseVoice offline ASR binary.
type SidecarConfig struct {
	FFmpegPath          string
	BinPath             string
	VADModelPath        string
	SenseVoiceModelPath string
	TokensPath          string
	Language            string  // default "zh"
	Threads             int     // default 4
	VADThreshold        float64 // default 0.56
	MinSilenceSec       float64 // default 0.42 (real breath/sentence pause on cleaned voice)
	MinSpeechSec        float64 // default 0.35
	MaxSpeechSec        float64 // default 24.0 (never artificially chop normal sentences mid-word)
}

// DefaultSidecarConfig resolves local data/sidecar and data/models paths relative to project root.
func DefaultSidecarConfig() (SidecarConfig, error) {
	ffmpegPath, err := exec.LookPath("ffmpeg")
	if err != nil {
		return SidecarConfig{}, fmt.Errorf("asr: ffmpeg not found in PATH: %w", err)
	}
	return SidecarConfig{
		FFmpegPath:          ffmpegPath,
		BinPath:             filepath.FromSlash("data/sidecar/sherpa-onnx/bin/sherpa-onnx-vad-with-offline-asr.exe"),
		VADModelPath:        filepath.FromSlash("data/models/silero_vad.onnx"),
		SenseVoiceModelPath: filepath.FromSlash("data/models/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/model.int8.onnx"),
		TokensPath:          filepath.FromSlash("data/models/sherpa-onnx-sense-voice-zh-en-ja-ko-yue-int8-2025-09-09/tokens.txt"),
		Language:            "zh",
		Threads:             4,
		VADThreshold:        0.56,
		MinSilenceSec:       0.42,
		MinSpeechSec:        0.35,
		MaxSpeechSec:        24.0,
	}, nil
}

// Validate checks that the sidecar executable and ONNX models exist on disk.
func (c SidecarConfig) Validate() error {
	checks := []struct {
		name string
		path string
	}{
		{"sherpa-onnx-vad-with-offline-asr binary", c.BinPath},
		{"silero vad model", c.VADModelPath},
		{"sense-voice model", c.SenseVoiceModelPath},
		{"sense-voice tokens", c.TokensPath},
	}
	for _, chk := range checks {
		if _, err := os.Stat(chk.path); err != nil {
			return fmt.Errorf("asr: missing %s at %s: %w", chk.name, chk.path, err)
		}
	}
	return nil
}

// ExtractWindowOptions defines which portion of a caster's media file to analyze.
type ExtractWindowOptions struct {
	CasterID    string
	MediaPath   string
	MatchZeroMs int64      // Source timestamp (ms) when match clock is 00:00
	SourceInMs  int64      // Start timestamp in source media (ms)
	SourceOutMs int64      // End timestamp in source media (ms); <=0 means full file
	OfficialPCM *PCM16Mono // Optional aligned official broadcast 16kHz PCM for echo cancellation
	AECMode     string     // "pbfdaf" (default) or "wiener"
	WorkDir     string
	KeepWAV     bool
}

// ExtractResult bundles per-caster segments, aligned 20ms envelope, and acoustic cancellation stats.
type ExtractResult struct {
	Segments    []director.Segment
	Envelope    *AlignedEnvelope
	CancelStats CancelStats
}

var sherpaLineRe = regexp.MustCompile(`^(\d+(?:\.\d+)?)\s+--\s+(\d+(?:\.\d+)?):\s*(.*)$`)

// ExtractAlignedPCM extracts a 16kHz mono PCM track for the given source window (used e.g. for official reference).
func ExtractAlignedPCM(ctx context.Context, ffmpegPath, mediaPath, workDir, tag string, sourceInMs, sourceOutMs int64) (*PCM16Mono, error) {
	if workDir == "" {
		workDir = filepath.FromSlash("data/work/asr")
	}
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, err
	}
	wavPath := filepath.Join(workDir, fmt.Sprintf("%s_16k.wav", sanitizeID(tag)))
	if err := extractMono16kWAV(ctx, ffmpegPath, mediaPath, wavPath, sourceInMs, sourceOutMs); err != nil {
		return nil, err
	}
	defer os.Remove(wavPath)
	return ReadWAV16Mono(wavPath)
}

// ExtractSegments extracts VAD+ASR segments without returning the envelope.
func ExtractSegments(ctx context.Context, cfg SidecarConfig, opt ExtractWindowOptions) ([]director.Segment, error) {
	res, err := ExtractSegmentsWithEnvelope(ctx, cfg, opt)
	if err != nil {
		return nil, err
	}
	return res.Segments, nil
}

// ExtractSegmentsWithEnvelope extracts 16kHz mono audio, optionally runs 65-tap Wiener official-audio
// cancellation to isolate pure caster speech, runs Silero VAD + SenseVoice on the isolated voice,
// and tags real sentence boundaries, residual official bleed, ad/filler, and excitement scores.
func ExtractSegmentsWithEnvelope(ctx context.Context, cfg SidecarConfig, opt ExtractWindowOptions) (ExtractResult, error) {
	if err := cfg.Validate(); err != nil {
		return ExtractResult{}, err
	}
	if opt.WorkDir == "" {
		opt.WorkDir = filepath.FromSlash("data/work/asr")
	}
	if err := os.MkdirAll(opt.WorkDir, 0o755); err != nil {
		return ExtractResult{}, err
	}

	safeID := sanitizeID(opt.CasterID)
	rawWavPath := filepath.Join(opt.WorkDir, fmt.Sprintf("%s_raw_16k.wav", safeID))
	if err := extractMono16kWAV(ctx, cfg.FFmpegPath, opt.MediaPath, rawWavPath, opt.SourceInMs, opt.SourceOutMs); err != nil {
		return ExtractResult{}, err
	}
	if !opt.KeepWAV {
		defer os.Remove(rawWavPath)
	}

	rawPCM, err := ReadWAV16Mono(rawWavPath)
	if err != nil {
		return ExtractResult{}, err
	}

	originAlignedMs := opt.SourceInMs - opt.MatchZeroMs
	env := BuildAlignedEnvelope(opt.CasterID, rawPCM, originAlignedMs)

	// If official broadcast audio is provided, cancel it via PBFDAF (default) or 65-tap Wiener FIR
	// so Silero VAD hears only the co-streamer's own voice and real sentence pauses.
	vadPCM := rawPCM
	vadWavPath := rawWavPath
	var cstats CancelStats
	if opt.OfficialPCM != nil {
		var (
			cleaned *PCM16Mono
			st      CancelStats
		)
		if strings.EqualFold(opt.AECMode, "wiener") {
			cleaned, st = CancelOfficialAudio(opt.OfficialPCM, rawPCM)
		} else {
			cleaned, st = CancelOfficialAudioPBFDAF(opt.OfficialPCM, rawPCM, DefaultPBFDAFOptions())
		}
		cstats = st
		if st.Applied {
			vadPCM = cleaned
			cleanWavPath := filepath.Join(opt.WorkDir, fmt.Sprintf("%s_clean_16k.wav", safeID))
			if err := writeWAV16Mono(cleanWavPath, cleaned.SampleRate, cleaned.Samples); err != nil {
				return ExtractResult{}, err
			}
			if !opt.KeepWAV {
				defer os.Remove(cleanWavPath)
			}
			vadWavPath = cleanWavPath
		}
	}

	rawSegs, err := runSherpaVADASR(ctx, cfg, vadWavPath)
	if err != nil {
		return ExtractResult{}, err
	}

	segs := make([]director.Segment, 0, len(rawSegs))
	cleanRMSVals := make([]float64, 0, len(rawSegs))

	for _, r := range rawSegs {
		text := cleanASRTailNoise(strings.TrimSpace(r.text))
		if text == "" {
			continue
		}
		rawRMS, rawPeak := rawPCM.SegmentLevels(r.startSec, r.endSec)
		cleanRMS, _ := vadPCM.SegmentLevels(r.startSec, r.endSec)
		erleDB := rawRMS - cleanRMS // Positive when official audio dominated this segment

		srcStartMs := opt.SourceInMs + int64(math.Round(r.startSec*1000.0))
		srcEndMs := opt.SourceInMs + int64(math.Round(r.endSec*1000.0))
		alignedStartMs := srcStartMs - opt.MatchZeroMs
		alignedEndMs := srcEndMs - opt.MatchZeroMs

		seg := director.Segment{
			CasterID:       opt.CasterID,
			StartMs:        alignedStartMs,
			EndMs:          alignedEndMs,
			SourceStart:    srcStartMs,
			SourceEnd:      srcEndMs,
			Text:           text,
			RMSdB:          round2(cleanRMS),
			PeakdB:         round2(rawPeak),
			IsAdOrFiller:   IsAdOrFillerText(text, r.endSec-r.startSec),
			IsOfficialOnly: cstats.Applied && erleDB >= 8.0 && cleanRMS < -24.0,
		}
		segs = append(segs, seg)
		if cleanRMS > -45.0 && !seg.IsOfficialOnly {
			cleanRMSVals = append(cleanRMSVals, cleanRMS)
		}
	}

	// Tag CleanStart / CleanEnd from genuine Silero VAD pauses (rejecting forced ~70ms max_speech splits).
	for i := range segs {
		if i == 0 {
			segs[i].CleanStart = (segs[i].SourceStart - opt.SourceInMs) >= 250
		} else {
			prevGapMs := segs[i].StartMs - segs[i-1].EndMs
			segs[i].CleanStart = prevGapMs >= 300
		}
		if i == len(segs)-1 {
			segs[i].CleanEnd = true
		} else {
			nextGapMs := segs[i+1].StartMs - segs[i].EndMs
			segs[i].CleanEnd = nextGapMs >= 300
		}
	}

	// Filter residual official-bleed spikes that survived Wiener cancellation at much lower volume than
	// the caster's real microphone level.
	medRMS, scaleRMS := robustBaseline(cleanRMSVals)
	for i := range segs {
		if cstats.Applied && segs[i].RMSdB < medRMS-9.0 && segs[i].RMSdB < -26.0 {
			segs[i].IsOfficialOnly = true
		}
		durSec := float64(segs[i].EndMs-segs[i].StartMs) / 1000.0
		if durSec < 0.2 {
			durSec = 0.2
		}
		z := (segs[i].RMSdB - medRMS) / scaleRMS
		if z < -2.0 {
			z = -2.0
		}
		if z > 3.0 {
			z = 3.0
		}
		energy := 1.0 + 0.28*z

		chars := countSpokenChars(segs[i].Text)
		cps := float64(chars) / durSec
		if cps >= 5.5 {
			energy += 0.12
		} else if cps <= 1.8 {
			energy -= 0.15
		}

		energy += KPLExcitementBonus(segs[i].Text)

		if energy < 0.35 {
			energy = 0.35
		}
		if energy > 2.30 {
			energy = 2.30
		}
		segs[i].EnergyScore = round2(energy)
	}

	return ExtractResult{
		Segments:    segs,
		Envelope:    env,
		CancelStats: cstats,
	}, nil
}

type rawUtterance struct {
	startSec float64
	endSec   float64
	text     string
}

func runSherpaVADASR(ctx context.Context, cfg SidecarConfig, wavPath string) ([]rawUtterance, error) {
	threads := cfg.Threads
	if threads <= 0 {
		threads = 4
	}
	lang := cfg.Language
	if lang == "" {
		lang = "zh"
	}
	args := []string{
		fmt.Sprintf("--silero-vad-model=%s", cfg.VADModelPath),
		fmt.Sprintf("--silero-vad-threshold=%.2f", cfg.VADThreshold),
		fmt.Sprintf("--silero-vad-min-silence-duration=%.2f", cfg.MinSilenceSec),
		fmt.Sprintf("--silero-vad-min-speech-duration=%.2f", cfg.MinSpeechSec),
		fmt.Sprintf("--silero-vad-max-speech-duration=%.1f", cfg.MaxSpeechSec),
		fmt.Sprintf("--sense-voice-model=%s", cfg.SenseVoiceModelPath),
		fmt.Sprintf("--sense-voice-language=%s", lang),
		"--sense-voice-use-itn=true",
		fmt.Sprintf("--tokens=%s", cfg.TokensPath),
		fmt.Sprintf("--num-threads=%d", threads),
		wavPath,
	}

	cmd := exec.CommandContext(ctx, cfg.BinPath, args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("asr: sherpa-onnx failed: %w\n%s", err, tailString(string(out), 800))
	}
	return ParseSherpaOutput(string(out)), nil
}

// ParseSherpaOutput extracts timestamped utterances from sherpa-onnx-vad-with-offline-asr output.
func ParseSherpaOutput(output string) []rawUtterance {
	var res []rawUtterance
	scanner := bufio.NewScanner(strings.NewReader(output))
	buf := make([]byte, 0, 256*1024)
	scanner.Buffer(buf, 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		m := sherpaLineRe.FindStringSubmatch(line)
		if len(m) != 4 {
			continue
		}
		st, err1 := strconv.ParseFloat(m[1], 64)
		ed, err2 := strconv.ParseFloat(m[2], 64)
		if err1 != nil || err2 != nil || ed <= st {
			continue
		}
		res = append(res, rawUtterance{
			startSec: st,
			endSec:   ed,
			text:     cleanASRTailNoise(strings.TrimSpace(m[3])),
		})
	}
	return res
}

func cleanASRTailNoise(s string) string {
	// Strip occasional interleaved sherpa-onnx stderr log lines like "num threads: 4".
	if idx := strings.Index(s, "num threads:"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func writeWAV16Mono(path string, sampleRate int, samples []float64) error {
	dataLen := len(samples) * 2
	buf := make([]byte, 44+dataLen)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataLen))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:32], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataLen))
	for i, s := range samples {
		if s > 1.0 {
			s = 1.0
		} else if s < -1.0 {
			s = -1.0
		}
		v := int16(math.Round(s * 32767.0))
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(v))
	}
	return os.WriteFile(path, buf, 0o644)
}

func extractMono16kWAV(ctx context.Context, ffmpegPath, mediaPath, wavPath string, sourceInMs, sourceOutMs int64) error {
	args := []string{"-hide_banner", "-loglevel", "error", "-y"}
	if sourceInMs > 0 {
		args = append(args, "-ss", fmt.Sprintf("%.3f", float64(sourceInMs)/1000.0))
	}
	args = append(args, "-i", mediaPath)
	if sourceOutMs > sourceInMs && sourceOutMs > 0 {
		durSec := float64(sourceOutMs-sourceInMs) / 1000.0
		args = append(args, "-t", fmt.Sprintf("%.3f", durSec))
	}
	args = append(args,
		"-map", "0:a:0",
		"-ac", "1",
		"-ar", "16000",
		"-c:a", "pcm_s16le",
		wavPath,
	)
	cmd := exec.CommandContext(ctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("asr: ffmpeg extract wav failed: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

var adKeywords = []string{
	"美团", "淘宝", "拼多多", "小黄车", "领券", "优惠券", "下单",
	"点点关注", "点个关注", "关注一下", "加个粉丝团", "粉丝团", "灯牌", "粉丝灯牌",
	"办卡", "续费", "感谢老板", "谢谢老板", "感谢送的", "礼物", "抽奖", "福袋",
	"禁止剧透", "房管", "禁言", "外卖", "扫码", "下载app",
	"直播间榜一", "直播间榜二", "微博加油", "狼队加油", "谢谢谢谢",
}

var fillerExact = map[string]bool{
	"嗯": true, "啊": true, "哦": true, "呃": true, "对": true,
	"好": true, "行": true, "是": true, "哇": true, "哎": true,
	"嗯嗯": true, "对对": true, "好好": true, "哈哈": true, "喂": true, "喂诶诶诶": true,
}

// IsAdOrFillerText detects promotional reads, gift shout-outs, or ultra-short filler utterances.
func IsAdOrFillerText(text string, durSec float64) bool {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return true
	}
	for _, kw := range adKeywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	cleaned := stripPunct(lower)
	if cleaned == "" {
		return true
	}
	// Nicknames can separate the acknowledgement from the gift by
	// several words. A gameplay reference to a rocket by itself is fine.
	thanks := strings.Count(cleaned, "感谢") + strings.Count(cleaned, "谢谢")
	if thanks >= 3 || thanks > 0 && (strings.Contains(cleaned, "送的") || strings.Contains(cleaned, "火箭") || strings.Contains(cleaned, "老板") || strings.Contains(cleaned, "嘉年华") || strings.Contains(cleaned, "送来")) {
		return true
	}
	if strings.Contains(cleaned, "领红包") || strings.Contains(cleaned, "发红包") {
		return true
	}
	if fillerExact[cleaned] && durSec < 1.5 {
		return true
	}
	if countSpokenChars(cleaned) <= 2 && durSec < 0.85 {
		return true
	}
	return false
}

var kplExciteKeywords = []struct {
	kw    string
	bonus float64
}{
	{"五杀", 0.45}, {"四杀", 0.40}, {"三杀", 0.35}, {"双杀", 0.25}, {"单杀", 0.30},
	{"团灭", 0.35}, {"一波", 0.30}, {"水晶", 0.25}, {"风暴龙王", 0.30}, {"抢龙", 0.35},
	{"反打", 0.25}, {"秒了", 0.25}, {"瞬秒", 0.30}, {"丝血", 0.25}, {"残血", 0.18},
	{"漂亮", 0.20}, {"太秀了", 0.28}, {"好秀", 0.22}, {"牛逼", 0.22}, {"卧槽", 0.22},
	{"完了", 0.18}, {"炸了", 0.22}, {"没了", 0.16}, {"拿下", 0.18}, {"闪现", 0.15},
	{"大招", 0.12}, {"开团", 0.18}, {"切后排", 0.20}, {"高地", 0.15},
}

// KPLExcitementBonus adds bounded domain excitement weight for KPL teamfight/climax terms.
func KPLExcitementBonus(text string) float64 {
	bonus := 0.0
	for _, item := range kplExciteKeywords {
		if strings.Contains(text, item.kw) {
			bonus += item.bonus
		}
	}
	if bonus > 0.55 {
		bonus = 0.55
	}
	return bonus
}

func countSpokenChars(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			n++
		}
	}
	return n
}

func stripPunct(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeID(id string) string {
	var b strings.Builder
	for _, r := range id {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "caster"
	}
	return b.String()
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func tailString(s string, maxLen int) string {
	if len(s) <= maxLen {
		return s
	}
	return s[len(s)-maxLen:]
}
