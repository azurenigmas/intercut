package live

import (
	"math"
	"slices"
	"sync"

	"github.com/azurenigmas/intercut/internal/director"
)

// One RMS value per 100 ms, in the native input clock. A new lane starts
// a fresh history after a discontinuity.
type envelopeHistory struct {
	mu            sync.Mutex
	bins          [400]float32
	end           int64
	next, samples int
	energy        float64
}

func (h *envelopeHistory) add(start int64, block []float32) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.end != 0 && start != h.end {
		clear(h.bins[:])
		h.next, h.samples, h.energy = 0, 0, 0
	}
	h.end = start + int64(len(block))
	for _, x := range block {
		h.energy += float64(x) * float64(x)
		h.samples++
		if h.samples == analysisRate/10 {
			h.bins[h.next] = float32(math.Sqrt(h.energy / float64(h.samples)))
			h.next = (h.next + 1) % len(h.bins)
			h.energy, h.samples = 0, 0
		}
	}
}

func (h *envelopeHistory) view() (r [400]float32, end int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n := copy(r[:], h.bins[h.next:])
	copy(r[n:], h.bins[:h.next])
	return r, h.end - int64(h.samples)
}

// ProgramSpan is in milliseconds on the output device clock.
type ProgramSpan struct {
	Source, Text string
	Start, End   int64
	mediaStart   int64
	JCut         bool
}

type ProgramMonitor struct {
	Direct        bool
	AppliedDelay  int
	NowMS         int64
	Levels        [2]float64
	MeterReady    bool
	History, Plan []ProgramSpan
}

// ControlMonitor returns just the fields the stage controls read (direct
// playback state and applied delay) without cloning or
// resolving the timeline history and planned spans. Interface telemetry
// stays lightweight while technical diagnostics are off.
func (s *Session) ControlMonitor() ProgramMonitor {
	m := ProgramMonitor{AppliedDelay: s.AppliedDelay()}
	m.Direct = s.Ready() && m.AppliedDelay == 0
	return m
}

func (s *Session) Monitor() ProgramMonitor {
	s.telemetryMu.RLock()
	m := ProgramMonitor{AppliedDelay: s.AppliedDelay(), NowMS: s.heard.Load() / 48, Levels: s.meterLU, MeterReady: s.meterReady, History: slices.Clone(s.committed), Plan: slices.Clone(s.preview)}
	m.Direct = s.Ready() && m.AppliedDelay == 0
	s.telemetryMu.RUnlock()
	// A committed scene can contain several utterances. Resolve it against
	// the immutable ASR view in the scene's own media clock.
	speech := map[string][]director.Segment{}
	for _, src := range s.snapshot() {
		if v := src.speech.Load(); v != nil {
			speech[src.profile.ID] = v.segments
		}
	}
	var spans []ProgramSpan
	for _, scene := range m.History {
		if scene.End == 0 {
			scene.End = s.renderedTo.Load() / 48
		}
		if scene.End < m.NowMS-20000 {
			continue
		}
		spans = appendUtterances(spans, scene, speech[scene.Source])
	}
	m.History = spans
	return m
}

func (s *Session) publishPlan(cuts []director.Cut, segments []director.Segment, shift int64) {
	spans := make([]ProgramSpan, 0, len(cuts))
	for _, cut := range cuts {
		span := ProgramSpan{Source: cut.CasterID, Start: cut.TimelineIn + shift, End: cut.TimelineOut + shift, JCut: cut.AudioLeadInMs > 0}
		span.mediaStart = cut.TimelineIn
		spans = appendUtterances(spans, span, segments)
	}
	s.telemetryMu.Lock()
	s.preview = spans
	s.telemetryMu.Unlock()
}

func (s *Session) commitSpan(at, mediaMS int64, id string, jcut bool) {
	s.telemetryMu.Lock()
	defer s.telemetryMu.Unlock()
	span := ProgramSpan{Start: at, mediaStart: mediaMS, Source: id, JCut: jcut}
	for _, p := range s.preview {
		if p.Source == id && at >= p.Start && at < p.End {
			span.Text = p.Text
			break
		}
	}
	if n := len(s.committed); n > 0 {
		s.committed[n-1].End = at
	}
	s.committed = append(s.committed, span)
	for len(s.committed) > 1 && s.committed[0].End < at-120000 {
		s.committed = s.committed[1:]
	}
	s.preview = nil
}

// Preserve gaps (director bridges) while attaching ASR text only to the
// part of the output actually covered by that sentence.
func appendUtterances(dst []ProgramSpan, base ProgramSpan, segments []director.Segment) []ProgramSpan {
	cursor := base.Start
	appendPart := func(end int64, text string) {
		if end <= cursor {
			return
		}
		part := base
		part.Start, part.End, part.Text = cursor, end, text
		part.JCut = base.JCut && cursor == base.Start
		dst = append(dst, part)
		cursor = end
	}
	for _, seg := range segments {
		if seg.CasterID != base.Source || seg.Text == "" {
			continue
		}
		a, b := seg.StartMs-base.mediaStart+base.Start, seg.EndMs-base.mediaStart+base.Start
		if b <= cursor || a >= base.End {
			continue
		}
		appendPart(max(cursor, a), "")
		appendPart(min(base.End, b), seg.Text)
	}
	appendPart(base.End, base.Text)
	return dst
}
