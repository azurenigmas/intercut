package live

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
)

const vadBlock = 512

type recognition struct {
	version     uint64
	segment     director.Segment
	pcm         []float32
	nativeStart int64
	nativeEnd   int64
}

func (s *Session) analyze(ctx context.Context, src *source) {
	if s.opts.VADDLL == "" {
		return
	}
	tick := time.NewTicker(60 * time.Millisecond)
	defer tick.Stop()
	var detector asr.SpeechDetector
	var frames *asr.FrameVAD
	var silero *asr.SileroFrames
	var probabilities, rawScores []float32
	defer func() {
		if silero != nil {
			silero.Close()
		}
		if frames != nil {
			frames.Close()
		}
		if detector != nil {
			detector.Close()
		}
	}()
	var version uint64
	var input *lane
	var admission *admission
	var cursor, origin, covered, rmsOrigin, rawStart int64
	var pending []recognition
	var all []director.Segment
	var natives []speechSpan
	var speech []speechSpan
	var envelope []float64
	var aec *asr.PBFDAFCanceller
	var referenceVersion uint64
	jobs := make(chan recognition, 6)
	results := make(chan recognition, 6)
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	defer func() { cancel(); <-done }()
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case job := <-jobs:
				if s.opts.Sidecar == nil {
					continue
				}
				valid := func() bool {
					current := src.track.Load()
					return src.accepts(current) && current.version == job.version && current.status.EligibleForDirector()
				}
				txt, err := transcribeUtterance(ctx, job.pcm, s.opts.Sidecar.Recognize, valid)
				if err != nil {
					if valid() && ctx.Err() == nil {
						s.event("asr_dropped", "source", src.profile.ID, "version", job.version, "samples", len(job.pcm), "detail", err.Error())
					}
					continue
				}
				job.segment.Text = txt
				job.segment.IsAdOrFiller = asr.IsAdOrFillerText(txt, float64(job.segment.EndMs-job.segment.StartMs)/1000)
				job.segment.EnergyScore = min(2.5, job.segment.EnergyScore+asr.KPLExcitementBonus(txt))
				select {
				case <-ctx.Done():
					return
				case results <- job:
				}

			}
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case result := <-results:
			if t := src.track.Load(); src.accepts(t) && result.version == version && t.version == version {
				all = append(all, result.segment)
				natives = append(natives, speechSpan{result.nativeStart, result.nativeEnd})
				s.speechRev.Add(1)
				s.event("utterance", "source", src.profile.ID, "version", version, "segment", result.segment)
			}
		case <-tick.C:
			permit := src.admission.Load()
			if permit == nil || s.playbackDelay() == 0 {
				if input != nil {
					input = nil
					src.speech.Store(nil)
					pending = nil
				}
				continue
			}
			l := src.input.Load()
			if l == nil || l != permit.lane || l.pcm.First() == l.pcm.End() {
				continue
			}
			t := src.track.Load()
			locked := src.accepts(t) && t.lane == l && t.status.EligibleForDirector()
			if !locked {
				t = &tracking{lane: l, offset: float64(l.origin)}
			}
			if admission != permit {
				input = nil
				admission = permit
			}
			gap := false
			if input == l {
				if next := l.pcm.Resume(cursor, vadBlock); next > cursor {
					gap = true
					cursor = next
				}
			}
			if gap || detector == nil || input != l || version != t.version {
				if detector != nil {
					detector.Close()
					detector = nil
				}
				var err error
				cfg := s.opts.SherpaConfig
				// Keep short onsets in the safety mask. A higher activation
				// threshold helps separate fast phrases over mixed game audio.
				// Max-duration splits still cannot start a normal turn.
				cfg.MinSilenceSec = min(cfg.MinSilenceSec, .30)
				cfg.MinSpeechSec = min(cfg.MinSpeechSec, .20)
				cfg.VADThreshold = max(cfg.VADThreshold, .67)
				detector, err = asr.NewLiveVAD(s.opts.VADDLL, cfg)
				if err != nil {
					s.sourceError(src, "VAD", err)
					return
				}
				if frames != nil {
					frames.Close()
				}
				// Keep the independent check on the audible mix, before AEC.
				framePath := filepath.Join(filepath.Dir(s.opts.VADDLL), "..", "..", "ten-vad", "ten_vad.dll")
				frames, err = asr.NewFrameVAD(framePath)
				if err != nil {
					s.event("frame_vad_unavailable", "source", src.profile.ID, "detail", err.Error())
				}
				if silero != nil {
					silero.Close()
				}
				silero, err = asr.NewSileroFrames(filepath.Join(filepath.Dir(s.opts.VADDLL), "onnxruntime.dll"), cfg.VADModelPath)
				if err != nil {
					s.event("silero_frames_unavailable", "source", src.profile.ID, "detail", err.Error())
				}
				rawScores = nil
				probabilities = nil
				if input != l {
					cursor = max(permit.first, l.pcm.First(), l.pcm.End()-int64(s.Delay()+5)*analysisRate)
					rawStart = cursor
					covered = cursor
					speech = nil
				} else if covered < cursor {
					// A recognition/alignment reset cannot certify the
					// trailing unclassified part of the preceding lane.
					speech = append(speech, speechSpan{covered, cursor})
					s.event("vad_span", "source", src.profile.ID, "version", l.epoch, "span", map[string]int64{"start": covered, "end": cursor})
				}
				input = l
				origin = cursor
				rmsOrigin = t.timeline(origin)
				version = t.version
				all = nil
				natives = nil
				s.speechRev.Add(1)
				envelope = nil
				pending = nil
				aec = asr.NewPBFDAFCanceller(asr.DefaultPBFDAFOptions())
				referenceVersion = 0
				s.event("analysis_start", "frame_vad", frames != nil, "silero_frames", silero != nil, "source", src.profile.ID, "version", version, "source_sample", cursor)
			}
			var official *tracking
			var officialSource *source
			if locked && !src.profile.IsOfficial {
				for _, other := range s.snapshot() {
					if !other.profile.IsOfficial {
						continue
					}
					ref := other.track.Load()
					if other.accepts(ref) && ref.status.EligibleForDirector() {
						official = ref
						officialSource = other
						break
					}
				}
			}
			if official == nil && referenceVersion != 0 {
				aec.ResetHistory()
				referenceVersion = 0
			}
			if official != nil && referenceVersion != official.version {
				aec = asr.NewPBFDAFCanceller(asr.DefaultPBFDAFOptions())
				referenceVersion = official.version
			}
			chunk := make([]float32, vadBlock)
			for i := 0; i < 48 && src.admission.Load() == permit && t.lane.pcm.Read(cursor, chunk); i++ {
				var reference []float64
				if official != nil && !officialSource.accepts(official) {
					break
				}
				if official != nil {
					reference = liveAECReference(t, official, cursor, vadBlock)
					if reference == nil && t.lane.pcm.End()-cursor < analysisRate/3 {
						break
					}
				}
				if frames != nil {
					probabilities = append(probabilities, frames.Probability(chunk[:vadBlock/2]), frames.Probability(chunk[vadBlock/2:]))
				}
				if silero != nil {
					rawScores = append(rawScores, silero.Probability(chunk))
				}
				rmsDB, _ := levels(chunk)
				envelope = append(envelope, math.Pow(10, rmsDB/20))
				if reference != nil {
					in, out := to64(chunk), make([]float64, vadBlock)
					for k := 0; k < vadBlock; k += 128 {
						aec.ProcessBlock(reference[k:k+128], in[k:k+128], out[k:k+128])
					}
					for k := range chunk {
						chunk[k] = float32(max(-1, min(1, out[k])))
					}
				} else if official != nil {
					aec.ResetHistory()
				}
				for _, speechBlock := range detector.Accept(chunk) {
					start := t.timeline(origin + speechBlock.Start)
					end := t.timeline(origin + speechBlock.Start + int64(len(speechBlock.Samples)))
					nativeStart, nativeEnd := origin+speechBlock.Start, origin+speechBlock.Start+int64(len(speechBlock.Samples))
					speech = append(speech, speechSpan{nativeStart, nativeEnd})
					covered = max(covered, nativeEnd)
					s.event("vad_span", "source", src.profile.ID, "version", l.epoch, "span", map[string]int64{"start": nativeStart, "end": nativeEnd})
					rms, peak := levels(speechBlock.Samples)
					duration := float64(end-start) / analysisRate
					clean := duration < s.opts.SherpaConfig.MaxSpeechSec-.5
					seg := director.Segment{CasterID: src.profile.ID, StartMs: start / 16, EndMs: (end + 15) / 16,
						SourceStart: (origin + speechBlock.Start) / 16, SourceEnd: (origin + speechBlock.Start + int64(len(speechBlock.Samples))) / 16,
						RMSdB: rms, PeakdB: peak, EnergyScore: min(2, max(0, (rms+45)/25)),
						CleanStart: clean, CleanEnd: clean}
					if locked {
						if len(pending) < 6 {
							pending = append(pending, recognition{version, seg, speechBlock.Samples, nativeStart, nativeEnd})
						} else {
							s.event("asr_dropped", "source", src.profile.ID, "version", version, "samples", len(speechBlock.Samples), "detail", "ASR 队列已满")
						}
					}
				}
				cursor += vadBlock
				if !detector.Speaking() {
					// Silero can backdate a new onset by the minimum speech
					// duration plus a block. Reserve another four blocks for
					// quantization and debounce, even at the direct edge.
					covered = max(covered, cursor-analysisRate/5-5*vadBlock)
				}
			}
			for len(pending) > 0 {
				select {
				case jobs <- pending[0]:
					pending[0] = recognition{}
					pending = pending[1:]
					continue
				default:
				}
				break
			}
			threshold := t.timeline(cursor) - 120*analysisRate
			for len(all) > 0 && all[0].EndMs*16 < threshold {
				all = all[1:]
				if len(natives) > 0 {
					natives = natives[1:]
				}
			}
			for len(speech) > 0 && speech[0].End < cursor-120*analysisRate {
				speech = speech[1:]
			}
			for len(envelope) > 1 && rmsOrigin < threshold {
				envelope = envelope[1:]
				if frames != nil {
					probabilities = probabilities[2:]
				}
				if silero != nil {
					rawScores = rawScores[1:]
				}
				rmsOrigin += vadBlock
			}
			pauses := &pauseMap{origin: cursor - int64(len(envelope))*vadBlock, levels: pauseLevels(envelope, probabilities, rawScores), speech: slices.Clone(probabilities)}
			s.mu.RLock()
			if src.admission.Load() != permit {
				s.mu.RUnlock()
				continue
			}
			l.safety.Store(&nativeSpeechView{start: max(rawStart, cursor-120*analysisRate), covered: covered, raw: slices.Clone(speech), pauses: pauses})
			src.speech.Store(&speechView{version: version, segments: slices.Clone(all), natives: slices.Clone(natives), rms: slices.Clone(envelope), rmsOrigin: rmsOrigin})
			s.rmsRev.Add(1)
			s.mu.RUnlock()
		}
	}
}

func levels(samples []float32) (float64, float64) {
	var sum, peak float64
	for _, v := range samples {
		x := float64(v)
		sum += x * x
		peak = max(peak, math.Abs(x))
	}
	return 10 * math.Log10(max(sum/float64(max(1, len(samples))), 1e-12)), 20 * math.Log10(max(peak, 1e-6))
}

func transcribeUtterance(parent context.Context, pcm []float32, recognize func(context.Context, []float32) (string, error), valid func() bool) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 9*time.Second)
	defer cancel()
	var text []string
	for len(pcm) > 0 {
		// Balance oversized requests. A full 25 s request can hit the
		// sidecar deadline under load while leaving a tiny trailing RPC.
		// RPC boundaries never become independent director candidates.
		parts := (len(pcm) + asr.LiveASRMaxSamples - 1) / asr.LiveASRMaxSamples
		n := (len(pcm) + parts - 1) / parts
		var part string
		var err error
		for attempt := 0; attempt < 2; attempt++ {
			if !valid() {
				return "", context.Canceled
			}
			if err := ctx.Err(); err != nil {
				return "", err
			}
			part, err = recognize(ctx, pcm[:n])
			if err == nil {
				break
			}
			if errors.Is(err, asr.ErrLiveASRInput) || errors.Is(err, asr.ErrLiveASRResponse) || errors.Is(err, context.Canceled) {
				return "", err
			}
			if attempt == 0 {
				timer := time.NewTimer(200 * time.Millisecond)
				select {
				case <-ctx.Done():
					timer.Stop()
					return "", ctx.Err()
				case <-timer.C:
				}
			}
		}
		if err != nil {
			return "", err
		}
		if part != "" {
			text = append(text, part)
		}
		pcm = pcm[n:]
	}
	if !valid() {
		return "", context.Canceled
	}
	return strings.Join(text, " "), nil
}

// liveAECReference maps the microphone's absolute, fractional sample clock
// to the official track. The positive reference lead is the same causal FIR
// margin used by the frozen offline AEC.
func liveAECReference(mic, ref *tracking, from int64, size int) []float64 {
	lead := asr.DefaultPBFDAFOptions().PreDelaySamples
	start := ref.sourceSample(mic.sessionSample(float64(from))) + float64(lead)
	if ref.permit != nil && int64(math.Floor(start))-1 < ref.permit.first {
		return nil
	}
	step := (1 + ref.drift) / (1 + mic.drift)
	return readFarrowReference(ref.lane.pcm, start, step, size, lead)
}

func readFarrowReference(pcm *ingest.PCMBuffer, start, step float64, size, lead int) []float64 {
	first := int64(math.Floor(start)) - 1
	last := int64(math.Floor(start+float64(size-1)*step)) + 2
	input := make([]float32, last-first+1)
	if !pcm.Read(first, input) {
		return nil
	}
	lag := float64(lead) - (start - float64(first))
	return asr.ResampleReferenceFarrow(to64(input), size, lag, (1-step)*1e6, lead)
}
