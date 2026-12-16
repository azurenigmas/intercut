package asr

import (
	"math"
	"math/rand"
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

func TestParseSherpaOutput(t *testing.T) {
	sample := `Creating recognizer ...
Elapsed seconds: 0.694 s
0.130 -- 4.520: 白起这一波闪现开团太漂亮了
5.100 -- 9.800: 感谢老板送的办卡，大家点点关注
`
	got := ParseSherpaOutput(sample)
	if len(got) != 2 {
		t.Fatalf("expected 2 utterances, got %d", len(got))
	}
	if got[0].startSec != 0.130 || got[0].endSec != 4.520 {
		t.Fatalf("unexpected timestamps: %+v", got[0])
	}
	if !IsAdOrFillerText(got[1].text, got[1].endSec-got[1].startSec) {
		t.Fatalf("expected ad utterance to be flagged: %q", got[1].text)
	}
	if IsAdOrFillerText(got[0].text, got[0].endSec-got[0].startSec) {
		t.Fatalf("unexpected ad flag on gameplay utterance: %q", got[0].text)
	}
	if b := KPLExcitementBonus(got[0].text); b < 0.3 {
		t.Fatalf("expected excitement bonus >= 0.3, got %.2f", b)
	}
}

func TestCancelOfficialAudioSynthetic(t *testing.T) {
	sr := 16000
	n := 4 * sr
	rng := rand.New(rand.NewSource(42))

	ref := make([]float64, n)
	for i := range ref {
		ref[i] = 0.25 * (rng.Float64()*2 - 1)
	}

	// Simulate caster stream = 0.7 * official delayed by +18 samples + caster voice in [2.0s..3.5s].
	sig := make([]float64, n)
	const trueLag = 18
	for i := range sig {
		if i-trueLag >= 0 {
			sig[i] += 0.7 * ref[i-trueLag]
		}
		if i >= 2*sr && i < int(3.5*float64(sr)) {
			sig[i] += 0.3 * math.Sin(2*math.Pi*440*float64(i)/float64(sr))
		}
	}

	clean, st := CancelOfficialAudio(&PCM16Mono{SampleRate: sr, Samples: ref}, &PCM16Mono{SampleRate: sr, Samples: sig})
	if !st.Applied {
		t.Fatalf("expected Wiener cancellation to apply, stats=%+v", st)
	}
	if st.FineLagSamples != trueLag {
		t.Fatalf("expected lag %d, got %d", trueLag, st.FineLagSamples)
	}

	rawSilDB, _ := (&PCM16Mono{SampleRate: sr, Samples: sig}).SegmentLevels(0.5, 1.5)
	cleanSilDB, _ := clean.SegmentLevels(0.5, 1.5)
	cleanVoiceDB, _ := clean.SegmentLevels(2.2, 3.2)
	t.Logf("silent official drop: %.1f -> %.1f dB (ERLE=%.1f dB); voice preserved: %.1f dB",
		rawSilDB, cleanSilDB, rawSilDB-cleanSilDB, cleanVoiceDB)
	if rawSilDB-cleanSilDB < 18.0 {
		t.Fatalf("expected >=18 dB cancellation on official-only span, got %.1f dB", rawSilDB-cleanSilDB)
	}
	if cleanVoiceDB < -16.0 {
		t.Fatalf("caster voice was overly attenuated: %.1f dB", cleanVoiceDB)
	}
}

func TestMarkOfficialCommentaryBleed(t *testing.T) {
	shared := make([]float64, 200)
	indep := make([]float64, 200)
	for i := range shared {
		if (i/7)%2 == 0 {
			shared[i] = 0.25
		} else {
			shared[i] = 0.04
		}
		if (i/13)%3 == 0 {
			indep[i] = 0.30
		} else {
			indep[i] = 0.08
		}
	}
	envs := map[string]*AlignedEnvelope{
		"shuye":   {CasterID: "shuye", OriginMs: 0, StepMs: 20, Values: shared},
		"naigai":  {CasterID: "naigai", OriginMs: 0, StepMs: 20, Values: shared},
		"shijian": {CasterID: "shijian", OriginMs: 0, StepMs: 20, Values: indep},
	}
	segs := []director.Segment{
		{CasterID: "shuye", StartMs: 0, EndMs: 4000, RMSdB: -18, Text: "谁能够在众神的见证之下捧杯"},
		{CasterID: "naigai", StartMs: 0, EndMs: 4000, RMSdB: -16, Text: "谁能够在众神的见证之下捧杯"},
		{CasterID: "shijian", StartMs: 0, EndMs: 4000, RMSdB: -10, Text: "这把前期阵容微博必须防守"},
	}
	MarkOfficialCommentaryBleed(envs, segs)
	if !segs[0].IsOfficialOnly || !segs[1].IsOfficialOnly {
		t.Fatalf("expected shared official commentary segments to be flagged: %+v", segs[:2])
	}
	if segs[2].IsOfficialOnly {
		t.Fatalf("unexpected official-only flag on independent caster: %+v", segs[2])
	}
}

func TestGiftAcknowledgementWithNickname(t *testing.T) {
	for _, text := range []string{"谢谢小明的火箭", "感谢蓝色星空送来的嘉年华", "谢谢甲谢谢乙谢谢丙", "直播间发红包了"} {
		if !IsAdOrFillerText(text, 4) {
			t.Errorf("missed %s", text)
		}
	}
	for _, text := range []string{"这波要感谢辅助转身救了他", "火箭打到了后排", "老板凳上还有替补"} {
		if IsAdOrFillerText(text, 4) {
			t.Errorf("lost %s", text)
		}
	}
}

func TestOverlapSymmetry(t *testing.T) {
	a, b := bigrams("上路上路，上路"), bigrams("上路上路大招交了")
	if a.overlap(b) != 1 || b.overlap(a) != 1 || a.overlap(bigrams("上路")) != 0 {
		t.Fatal("short or repeated bigrams")
	}
}
