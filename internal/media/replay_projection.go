package media

import (
	"errors"
	"fmt"
	"math"

	"github.com/azurenigmas/intercut/internal/director"
)

// RenderedSegmentProjection maps one cut of the final EDL onto programme
// output samples (48 kHz, half-open ranges relative to the sequence start) and
// onto that cut's aligned source timeline. The first and last cuts and a
// single-cut plan are all represented.
type RenderedSegmentProjection struct {
	Index            int
	CasterID         string
	FrameStart       int
	FrameCount       int
	StartSample      int64
	EndSample        int64
	AudioStartSample int64
	AudioEndSample   int64
	FadeInStart      int64
	FadeInEnd        int64
	FadeOutStart     int64
	FadeOutEnd       int64
	SoloStartSample  int64
	SoloEndSample    int64
	StartMs          float64
	EndMs            float64
	AudioStartMs     float64
	AudioEndMs       float64
	SoloStartMs      float64
	SoloEndMs        float64
	JCut             bool
}

// RenderedProjection is the read-only projection of an entire final EDL.
type RenderedProjection struct {
	FPS              int
	FrameTotal       int
	TotalSamples     int64
	CrossfadeFrames  int64
	LoudnormEstimate bool
	Segments         []RenderedSegmentProjection
}

// ProjectRenderedSegments projects the final EDL onto programme output samples
// using the same computeCutFrameSpans/computeAudioSeamSamples helpers as the
// lookahead master, so audits and offline indexing share its rounding and J/L
// cut offsets. When loudnorm is true the FFmpeg loudnorm rendering mode is
// assumed: audio is sliced per frame span without the lookahead master's J/L
// seam shifts. FFmpeg's input seeking cannot be sample-verified here, so the
// result is marked LoudnormEstimate.
func ProjectRenderedSegments(cuts []director.Cut, fps, crossfadeMs int, loudnorm bool) (RenderedProjection, error) {
	if len(cuts) == 0 {
		return RenderedProjection{}, errors.New("media: empty plan for projection")
	}
	if fps <= 0 {
		return RenderedProjection{}, fmt.Errorf("media: invalid projection frame rate %d", fps)
	}
	if crossfadeMs <= 0 {
		if loudnorm {
			crossfadeMs = 15
		} else {
			crossfadeMs = DefaultLookaheadMasterConfig().CrossfadeMs
		}
	}
	spans, totalSamples := computeCutFrameSpans(cuts, fps)
	if totalSamples <= 0 {
		return RenderedProjection{}, errors.New("media: zero projection length")
	}
	totalFrames := 0
	for _, span := range spans {
		totalFrames += span.frameCount
	}
	fadeFrames := int64(crossfadeMs) * masterSampleRate / 1000
	out := RenderedProjection{
		FPS:              fps,
		FrameTotal:       totalFrames,
		TotalSamples:     int64(totalSamples),
		CrossfadeFrames:  fadeFrames,
		LoudnormEstimate: loudnorm,
		Segments:         make([]RenderedSegmentProjection, len(cuts)),
	}
	aligned := func(i int, sample int64) float64 {
		return float64(cuts[i].TimelineIn) + float64(sample-int64(spans[i].startSample))*1000.0/float64(masterSampleRate)
	}
	frameCursor := 0
	if loudnorm {
		for i, cut := range cuts {
			start := int64(spans[i].startSample)
			end := int64(spans[i].endSample)
			exactDurSec := float64(spans[i].frameCount) / float64(fps)
			fadeSec := float64(crossfadeMs) / 1000.0
			if fadeSec*2.5 > exactDurSec {
				fadeSec = exactDurSec * 0.15
			}
			fade := int64(math.Round(fadeSec * float64(masterSampleRate)))
			if fade < 0 {
				fade = 0
			}
			if fade*2 > end-start {
				fade = (end - start) / 2
			}
			seg := RenderedSegmentProjection{
				Index: i, CasterID: cut.CasterID,
				FrameStart:  frameCursor,
				FrameCount:  spans[i].frameCount,
				StartSample: start, EndSample: end,
				AudioStartSample: start, AudioEndSample: end,
				FadeInStart: start, FadeInEnd: start + fade,
				FadeOutStart: end - fade, FadeOutEnd: end,
				SoloStartSample: start + fade, SoloEndSample: end - fade,
				JCut: cut.AudioLeadInMs > 0,
			}
			frameCursor += spans[i].frameCount
			seg.StartMs, seg.EndMs = aligned(i, start), aligned(i, end)
			seg.AudioStartMs, seg.AudioEndMs = seg.StartMs, seg.EndMs
			seg.SoloStartMs, seg.SoloEndMs = aligned(i, seg.SoloStartSample), aligned(i, seg.SoloEndSample)
			out.Segments[i] = seg
		}
		return out, nil
	}
	seams, _ := computeAudioSeamSamples(cuts, spans, totalSamples)
	halfFade := fadeFrames / 2
	clamp := func(sample int64) int64 {
		if sample < 0 {
			return 0
		}
		if sample > int64(totalSamples) {
			return int64(totalSamples)
		}
		return sample
	}
	filterFrameStart := 0
	for i, cut := range cuts {
		start := int64(spans[i].startSample)
		end := int64(spans[i].endSample)
		audioStart := int64(seams[i])
		audioEnd := int64(seams[i+1])
		seg := RenderedSegmentProjection{
			Index: i, CasterID: cut.CasterID,
			FrameStart:       filterFrameStart,
			FrameCount:       spans[i].frameCount,
			StartSample:      start,
			EndSample:        end,
			AudioStartSample: audioStart,
			AudioEndSample:   audioEnd,
			FadeInStart:      audioStart,
			FadeInEnd:        audioStart,
			FadeOutStart:     audioEnd,
			FadeOutEnd:       audioEnd,
			SoloStartSample:  audioStart,
			SoloEndSample:    audioEnd,
			JCut:             cut.AudioLeadInMs > 0 || i > 0 && cuts[i-1].AudioTrailOutMs > 0,
		}
		if i > 0 {
			seg.FadeInStart = clamp(audioStart - halfFade)
			seg.FadeInEnd = clamp(audioStart + halfFade)
			seg.SoloStartSample = clamp(audioStart + halfFade)
		}
		if i < len(cuts)-1 {
			seg.FadeOutStart = clamp(audioEnd - halfFade)
			seg.FadeOutEnd = clamp(audioEnd + halfFade)
			seg.SoloEndSample = clamp(audioEnd - halfFade)
		}
		if seg.SoloEndSample < seg.SoloStartSample {
			seg.SoloEndSample = seg.SoloStartSample
		}
		seg.StartMs, seg.EndMs = aligned(i, start), aligned(i, end)
		seg.AudioStartMs, seg.AudioEndMs = aligned(i, audioStart), aligned(i, audioEnd)
		seg.SoloStartMs = aligned(i, seg.SoloStartSample)
		seg.SoloEndMs = aligned(i, seg.SoloEndSample)
		out.Segments[i] = seg
		filterFrameStart += spans[i].frameCount
	}
	return out, nil
}
