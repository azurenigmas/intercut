package live

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

func TestLongUtteranceCannotBlockNextRecognition(t *testing.T) {
	var sizes []int
	recognize := func(_ context.Context, pcm []float32) (string, error) {
		sizes = append(sizes, len(pcm))
		if len(pcm) > asr.LiveASRMaxSamples {
			t.Fatal("oversized request")
		}
		return "句", nil
	}
	if text, err := transcribeUtterance(t.Context(), make([]float32, 31*analysisRate), recognize, func() bool { return true }); err != nil || text != "句 句" {
		t.Fatalf("%q %v", text, err)
	}
	attempts := 0
	bad := func(context.Context, []float32) (string, error) { attempts++; return "", asr.ErrLiveASRResponse }
	if _, err := transcribeUtterance(t.Context(), make([]float32, 1), bad, func() bool { return true }); !errors.Is(err, asr.ErrLiveASRResponse) || attempts != 1 {
		t.Fatal(err, attempts)
	}
	retry := func(context.Context, []float32) (string, error) {
		attempts++
		return "", errors.New("temporary network failure")
	}
	if _, err := transcribeUtterance(t.Context(), make([]float32, 1), retry, func() bool { return true }); err == nil || attempts != 3 {
		t.Fatal(err, attempts)
	}
	if _, err := transcribeUtterance(t.Context(), make([]float32, analysisRate), recognize, func() bool { return true }); err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 3 || sizes[0] != 31*analysisRate/2 || sizes[1] != 31*analysisRate/2 {
		t.Fatal(sizes)
	}
}

func TestBudgetShrinkDoesNotWaitForFullPCMChannel(t *testing.T) {
	s := &Session{ctx: t.Context(), pcm: make(chan []float32, 3)}
	p := programme{session: s, master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(60))}
	for i := 0; i < cap(s.pcm); i++ {
		s.pcm <- []float32{-1, 1}
	}
	p.master.Push(make([]float32, 6*media.LiveRate*2), p.emit)
	done := make(chan struct{})
	// The race detector instruments 3.5 seconds of oversampled DSP.
	// Time channel backpressure separately from that CPU work.
	p.master.SetBudget(media.Budget(12), p.emit)
	go func() { p.flushPCM(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("master release blocked the director")
	}
	if len(p.pendingPCM) < 20 || p.emitted != 0 {
		t.Fatal(len(p.pendingPCM), p.emitted)
	}
	<-s.pcm
	first := p.pendingPCM[0]
	p.flushPCM()
	<-s.pcm
	<-s.pcm
	if got := <-s.pcm; len(got) != len(first) || &got[0] != &first[0] {
		t.Fatal("pending PCM was reordered")
	}
}

func TestStartupWaitsForPendingPCMButCrossesConfirmedHole(t *testing.T) {
	s := &Session{ctx: t.Context()}
	buf := ingest.NewPCMBuffer(2, 10*media.LiveRate)
	v := programmeSlot(t, "test")
	v.audio = buf
	p := programme{session: s, master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(12)), active: v}
	if p.mix() || p.cursor != 0 {
		t.Fatal("advanced before decoder produced audio")
	}
	buf.Add(ingest.PCM{Samples: make([]float32, 2*programBlock)})
	if !p.mix() || p.mix() {
		t.Fatal("must wait at undecoded tail")
	}
	buf.Add(ingest.PCM{Start: 2 * programBlock, Samples: make([]float32, 8*media.LiveRate)})
	for range 350 {
		if !p.mix() {
			t.Fatalf("stalled at %d", p.cursor)
		}
	}
	if p.missing != programBlock || len(p.pendingPCM) == 0 {
		t.Fatal(p.missing, len(p.pendingPCM))
	}
}

func TestRecentAudioSearchReacquiresEightSecondOffset(t *testing.T) {
	random := rand.New(rand.NewSource(21))
	const frames = 24 * analysisRate
	ref := make([]float32, frames)
	for i := range ref {
		ref[i] = float32(random.Float64() - .5)
	}
	makeLane := func(pcm []float32) *lane {
		l := &lane{pcm: ingest.NewPCMBuffer(1, frames)}
		l.pcm.Add(ingest.PCM{Samples: pcm})
		return l
	}
	for _, delay := range []float64{8.4, -8.4, 14.2, -14.2} {
		samples := int(delay * analysisRate)
		sig := make([]float32, frames)
		for i := range sig {
			if i-samples >= 0 && i-samples < frames {
				sig[i] = ref[i-samples]
			}
		}
		obs, _ := searchAdmittedAudio(&admission{lane: makeLane(ref)}, &admission{lane: makeLane(sig)}, 0, frames, 0, 15)
		if !obs.Valid || math.Abs(obs.OffsetMs-delay*1000) > 1 {
			t.Fatalf("%v: %+v", delay, obs)
		}
	}
	unrelated := make([]float32, frames)
	for i := range unrelated {
		unrelated[i] = float32(random.Float64() - .5)
	}
	if obs, _ := searchAdmittedAudio(&admission{lane: makeLane(ref)}, &admission{lane: makeLane(unrelated)}, 0, frames, 0, 15); obs.Valid {
		t.Fatalf("unrelated speech produced %+v", obs)
	}
}

func TestPreciseClockCanCorrectAnAudioLock(t *testing.T) {
	a := acquisition{lane: &lane{}, tracker: newLiveTracker("room"), lastState: align.StateLocked}
	a.tracker.ObserveAudio(1, align.AudioLagObservation{OffsetMs: 4000, PSR: 30, Valid: true})
	a.tracker.ObserveAudio(2, align.AudioLagObservation{OffsetMs: 4000, PSR: 30, Valid: true})
	if a.visualTick(3, clockHint{sourceMS: 10000, sec: 10, conf: .96}, 10000, 0) {
		t.Fatal("one visual outlier reset the track")
	}
	if !a.visualTick(7, clockHint{sourceMS: 14000, sec: 14, conf: .96}, 14000, 0) {
		t.Fatal("two distinct edges did not correct the audio lock")
	}
	if got := a.tracker.Tick(23); got.State != align.StateLocked || math.Abs(got.OffsetMs) > 1 {
		t.Fatalf("visual lock lost through one missed probe: %+v", got)
	}
}

func TestLiveAECCancelsEchoAheadOfReference(t *testing.T) {
	random := rand.New(rand.NewSource(51))
	const samples = 9 * analysisRate
	ref := make([]float32, samples)
	for i := range ref {
		ref[i] = float32((random.Float64() - .5) * .14)
	}
	l := &lane{pcm: ingest.NewPCMBuffer(1, samples)}
	l.pcm.Add(ingest.PCM{Samples: ref})
	anchor, mic := &tracking{lane: l}, &tracking{}
	aec := asr.NewPBFDAFCanceller(asr.DefaultPBFDAFOptions())
	var before, after float64
	for i := 0; i+vadBlock+128 < len(ref); i += vadBlock {
		r := liveAECReference(mic, anchor, int64(i), vadBlock)
		in, out := to64(ref[i+32:i+32+vadBlock]), make([]float64, vadBlock)
		for k := 0; k < vadBlock; k += 128 {
			aec.ProcessBlock(r[k:k+128], in[k:k+128], out[k:k+128])
		}
		if i > 5*analysisRate {
			for j, v := range in {
				before += v * v
				after += out[j] * out[j]
			}
		}
	}
	if erle := 10 * math.Log10(before/after); erle < 18 {
		t.Fatalf("advanced-echo ERLE %.2f dB", erle)
	}
}

func TestLiveFarrowKeepsFractionAcrossBlocks(t *testing.T) {
	const slope = .001
	r := ingest.NewPCMBuffer(1, 2000)
	pcm := make([]float32, 2000)
	for i := range pcm {
		pcm[i] = float32(float64(i) * slope)
	}
	r.Add(ingest.PCM{Samples: pcm})
	const start, step = 72.375, 1.00017
	for block := 0; block < 3; block++ {
		offset := block * vadBlock
		got := readFarrowReference(r, start+float64(offset)*step, step, vadBlock, 64)
		for i, v := range got {
			if want := (start + float64(offset+i)*step) * slope; math.Abs(v-want) > 2e-7 {
				t.Fatal(i, v, want)
			}
		}
	}
}

func TestRapidCutKeepsBothRetiringScenesWithoutSilence(t *testing.T) {
	a, b, c := programmeSlot(t, "a"), programmeSlot(t, "b"), programmeSlot(t, "c")
	aStopped, bStopped := false, false
	a.stop = func() { aStopped = true }
	b.stop = func() { bStopped = true }
	s := &Session{ctx: t.Context()}
	p := programme{session: s, active: a, cursor: 4800 - media.LiveFade/2, delay: 60,
		master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(60))}
	first := &transition{source: b.source, track: b.track, slot: b, oldAt: 4800, newAt: 4800, videoAt: 4800, delay: 60, mode: "mpc"}
	if !p.splice(first) {
		t.Fatal("first cut failed")
	}
	b.source.track.Store(nil)
	b.audio = ingest.NewPCMBuffer(2, media.LiveRate)
	at := p.cursor + media.LiveFade/2
	p.next = &transition{source: c.source, track: c.track, slot: c, oldAt: at, newAt: at, videoAt: at, delay: 60, mode: "media-gap", opened: time.Now()}
	p.prepare()
	if !p.mix() || p.active != c || p.missing != 0 || len(p.retiring) != 2 {
		t.Fatalf("fallback while retiring: %+v", p.retiring)
	}
	if aStopped || bStopped {
		t.Fatal("a scene was retired before the audio clock reached it")
	}
	p.collectRetired(p.retiring[0].retireAt)
	if !aStopped || bStopped || len(p.retiring) != 1 {
		t.Fatal("first scene was not reclaimed independently")
	}
	p.collectRetired(p.retiring[0].retireAt)
	if !bStopped || len(p.retiring) != 0 {
		t.Fatal("second scene was not reclaimed")
	}
}

func TestOversizeRecognitionKeepsAllSamples(t *testing.T) {
	for _, size := range []int{428608, asr.LiveASRMaxSamples + 1, 2*asr.LiveASRMaxSamples + 7} {
		pcm := make([]float32, size)
		offset, small, large := 0, asr.LiveASRMaxSamples, 0
		_, err := transcribeUtterance(t.Context(), pcm, func(_ context.Context, part []float32) (string, error) {
			if len(part) == 0 || len(part) > asr.LiveASRMaxSamples || &part[0] != &pcm[offset] {
				t.Fatalf("invalid chunk at %d", offset)
			}
			offset += len(part)
			small, large = min(small, len(part)), max(large, len(part))
			return "句", nil
		}, func() bool { return true })
		if err != nil || offset != size || large-small > 1 {
			t.Fatal(size, offset, small, large, err)
		}
	}
}
