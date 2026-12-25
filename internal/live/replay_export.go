package live

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/media"
)

// ErrNoHighlight reports that the session recorded no highlight candidate at
// all. A session with records that are merely unusable returns
// ErrHighlightUnavailable with reasons instead.
var ErrNoHighlight = errors.New("no highlight candidate is available")

// replayAuthorizeHook is a test seam invoked before every publication
// authorization check. It is nil in production.
var replayAuthorizeHook func(HighlightEvent)

// pcmReadable reports whether the programme PCM is continuously retained for
// the half-open range [start, end).
func (h *replayHistory) pcmReadable(start, end int64) bool {
	if h == nil || start < 0 || end <= start {
		return false
	}
	return replayPCMCovers(h.pcm, start, end)
}

// replayCovers reports whether picture and programme PCM are continuously
// retained for the half-open range [start, end).
func (s *Session) replayCovers(start, end int64) bool {
	h := s.replay
	if h == nil {
		return false
	}
	return h.coversReplay(start, end)
}

// highlightContinuityBounds narrows [lower, upper] to the audio continuity
// segment that contains the candidate's core. It never expands the range and
// refuses (ok=false) when the segment cannot be proven from the audio span
// table; an unknown continuity segment is never allowed to export the whole
// window blindly.
func (s *Session) highlightContinuityBounds(ev HighlightEvent, lower, upper int64) (int64, int64, bool) {
	a := s.audio
	if a == nil || upper <= lower {
		return 0, 0, false
	}
	a.spanMu.RLock()
	defer a.spanMu.RUnlock()
	mid := ev.CoreStartSample + (ev.CoreEndSample-ev.CoreStartSample)/2
	idx := -1
	for i := range a.spans {
		sp := &a.spans[i]
		if sp.o1 <= ev.CoreStartSample || sp.o0 >= ev.CoreEndSample || sp.epoch != ev.OutputEpoch || sp.continuity != ev.ContinuityID {
			continue
		}
		if sp.o0 <= mid && mid < sp.o1 {
			idx = i
			break
		}
		if idx < 0 {
			idx = i
		}
	}
	if idx < 0 {
		return 0, 0, false
	}
	segStart, segEnd := a.spans[idx].o0, a.spans[idx].o1
	cont, epoch := a.spans[idx].continuity, a.spans[idx].epoch
	for i := idx - 1; i >= 0; i-- {
		sp := &a.spans[i]
		if sp.epoch != epoch || sp.continuity != cont || sp.o1 != segStart {
			break
		}
		segStart = sp.o0
	}
	for i := idx + 1; i < len(a.spans); i++ {
		sp := &a.spans[i]
		if sp.epoch != epoch || sp.continuity != cont || sp.o0 != segEnd {
			break
		}
		segEnd = sp.o1
	}
	if segStart > ev.CoreStartSample || segEnd < ev.CoreEndSample {
		return 0, 0, false
	}
	lower = max(lower, segStart)
	upper = min(upper, segEnd)
	if upper <= lower {
		return 0, 0, false
	}
	return lower, upper, true
}

// highlightExportPlan is the frame-exact export window chosen for one
// highlight candidate.
type highlightExportPlan struct {
	start, end   int64
	frames, span int64
	markers      []media.ReplayMarker
	meta         *media.ReplayExportMeta
}

func markerReason(reason string) string {
	switch reason {
	case ReasonPinned, ReasonBoomerang, ReasonContrast, ReasonComplementary, ReasonClimax, ReasonFairness, ReasonRelay,
		ReasonUserSkip, ReasonUserFocus,
		"mpc", "start", "delay", "bridge", "media-gap", "mode", "retime", "rendition", "cut":
		return reason
	}
	return ""
}

// shrinkHighlightContext distributes a bounded context budget on both sides of
// the core, preserving the requested margins as far as possible.
func shrinkHighlightContext(leftWant, rightWant, budget int64) (int64, int64) {
	if leftWant < 0 {
		leftWant = 0
	}
	if rightWant < 0 {
		rightWant = 0
	}
	if leftWant+rightWant <= budget {
		return leftWant, rightWant
	}
	if budget <= 0 || leftWant+rightWant <= 0 {
		return 0, 0
	}
	left := budget * leftWant / (leftWant + rightWant)
	right := budget - left
	if left > leftWant {
		left = leftWant
		right = budget - left
	}
	if right > rightWant {
		right = rightWant
		left = budget - right
	}
	if left < 0 {
		left = 0
	}
	if right < 0 {
		right = 0
	}
	return left, right
}

// planHighlightExport selects a frame-aligned export interval that contains
// the candidate's frozen core, fills bounded context around it and derives the
// bounded markers. A non-empty reason means this candidate cannot be exported
// right now and the next candidate may be tried.
func planHighlightExport(ev HighlightEvent, fps int, lower, upper int64, cuts []replayCut) (highlightExportPlan, string) {
	var plan highlightExportPlan
	if ev.Kind != HighlightClimax && ev.Kind != HighlightBoomerang {
		return plan, fmt.Sprintf("unsupported kind %q", ev.Kind)
	}
	if math.IsNaN(ev.Score) || math.IsInf(ev.Score, 0) || ev.Score < 0 || ev.Score > 1 {
		return plan, "score is outside 0..1"
	}
	if fps <= 0 {
		return plan, "invalid frame rate"
	}
	fps64 := int64(fps)
	coreStart, coreEnd := ev.CoreStartSample, ev.CoreEndSample
	if coreEnd <= coreStart {
		coreStart, coreEnd = ev.StartSample, ev.EndSample
	}
	if coreEnd <= coreStart {
		return plan, "empty core range"
	}
	var setup, payoff *HighlightPhrase
	if ev.Kind == HighlightBoomerang {
		if ev.Setup == nil || ev.Payoff == nil {
			return plan, "boomerang is missing its setup or payoff phrase"
		}
		setup, payoff = ev.Setup, ev.Payoff
		if setup.EndSample <= setup.StartSample || payoff.EndSample <= payoff.StartSample ||
			setup.StartSample >= payoff.EndSample {
			return plan, "boomerang phrase ranges are invalid"
		}
		coreStart = min(coreStart, min(setup.StartSample, payoff.StartSample))
		coreEnd = max(coreEnd, max(setup.EndSample, payoff.EndSample))
	}
	maxLen := int64(replayMaxHighlight/time.Second) * media.LiveRate
	if coreStart < 0 || coreEnd <= coreStart {
		return plan, "invalid core range"
	}
	coreLen := coreEnd - coreStart
	if coreLen > maxLen {
		return plan, "core range exceeds 45 seconds"
	}
	if coreStart < lower || coreEnd > upper {
		return plan, fmt.Sprintf("core range %d..%d is not fully retained (%d..%d)", coreStart, coreEnd, lower, upper)
	}
	// The index supplies its preferred context window in Start/End; fall back
	// to the documented margins when it is absent. Context may be reduced but
	// the frozen core is never cut.
	wantStart, wantEnd := ev.StartSample, ev.EndSample
	if wantEnd <= wantStart {
		if ev.Kind == HighlightBoomerang {
			wantStart = coreStart - 2*media.LiveRate
			wantEnd = coreEnd + 3*media.LiveRate
		} else {
			peak := ev.PeakSample
			if peak < coreStart || peak > coreEnd {
				peak = min(max(peak, coreStart), coreEnd)
			}
			wantStart = peak - 12*media.LiveRate
			wantEnd = peak + 8*media.LiveRate
		}
	}
	if wantStart > coreStart {
		wantStart = coreStart
	}
	if wantEnd < coreEnd {
		wantEnd = coreEnd
	}
	availStart := max(wantStart, lower)
	availEnd := min(wantEnd, upper)
	if availStart > coreStart {
		availStart = coreStart
	}
	if availEnd < coreEnd {
		availEnd = coreEnd
	}
	if availEnd-availStart > maxLen {
		left, right := shrinkHighlightContext(coreStart-availStart, availEnd-coreEnd, maxLen-coreLen)
		availStart = coreStart - left
		availEnd = coreEnd + right
	}
	available := availEnd - availStart
	if available < coreLen {
		return plan, "not enough retained context around the core"
	}
	spanFor := func(f int64) int64 { return f * media.LiveRate / fps64 }
	maxFrames := int64(replayMaxHighlight/time.Second) * fps64
	frames := available * fps64 / media.LiveRate
	if frames > maxFrames {
		frames = maxFrames
	}
	if frames < 1 {
		return plan, "core cannot fit a complete frame interval"
	}
	span := spanFor(frames)
	for frames < maxFrames && spanFor(frames+1) <= available && spanFor(frames+1) <= maxLen {
		frames++
		span = spanFor(frames)
	}
	if span < coreLen {
		return plan, "core cannot fit inside a complete frame interval"
	}
	if span > available || span > maxLen {
		return plan, "core cannot fit inside the retained context"
	}
	if frames < fps64 {
		// At least one second of complete frames is required.
		return plan, "core cannot fit a complete frame interval of at least one second"
	}
	lo := max(availStart, coreEnd-span)
	hi := min(availEnd-span, coreStart)
	if lo > hi {
		return plan, "core cannot be placed inside the frame-aligned window"
	}
	start := wantStart
	if start < lo {
		start = lo
	}
	if start > hi {
		start = hi
	}
	end := start + span
	if start > coreStart || coreEnd > end || end-start != span {
		return plan, "core is not covered by the export range"
	}
	tags := media.CleanEvidenceTags(ev.EvidenceTags)
	markers := make([]media.ReplayMarker, 0, 8)
	addRole := func(kind string, a, b int64) bool {
		if a < start || b > end || b <= a {
			return false
		}
		in := (a - start) * fps64 / media.LiveRate
		out := ((b-start)*fps64 + media.LiveRate - 1) / media.LiveRate
		if in < 0 {
			in = 0
		}
		if out > frames {
			out = frames
		}
		if in >= out {
			return false
		}
		markers = append(markers, media.ReplayMarker{ID: ev.ID, Kind: kind, InFrame: in, OutFrame: out,
			EvidenceTags: append([]string(nil), tags...)})
		return true
	}
	if ev.Kind == HighlightBoomerang {
		if !addRole(media.MarkerSetup, setup.StartSample, setup.EndSample) {
			return plan, "setup phrase is not fully inside the export range"
		}
		if !addRole(media.MarkerPayoff, payoff.StartSample, payoff.EndSample) {
			return plan, "payoff phrase is not fully inside the export range"
		}
	} else if !addRole(media.MarkerAnchor, coreStart, coreEnd) {
		return plan, "anchor phrase is not fully inside the export range"
	}
	for i, cut := range cuts {
		if cut.sample < start || cut.sample >= end {
			continue
		}
		in := (cut.sample - start) * fps64 / media.LiveRate
		if in < 0 || in >= frames {
			continue
		}
		id := cut.id
		if id == 0 {
			id = uint64(i + 1)
		}
		markers = append(markers, media.ReplayMarker{ID: id, Kind: media.MarkerCut, InFrame: in, OutFrame: in + 1,
			DirectorReason: markerReason(cut.reason)})
	}
	plan = highlightExportPlan{
		start: start, end: end, frames: frames, span: span, markers: markers,
		meta: &media.ReplayExportMeta{Mode: "highlight", HighlightID: ev.ID, Kind: ev.Kind, Score: ev.Score,
			EvidenceTags: append([]string(nil), tags...), StartSample: start, EndSample: end},
	}
	return plan, ""
}

// ExportLatestHighlight selects the highest-scoring usable unexported highlight from
// the last heard 60 seconds and exports it as an editable directory plus its
// ZIP archive. It never falls back to the latest recent interval.
func (s *Session) ExportLatestHighlight(ctx context.Context, directory string) (HighlightExportResult, error) {
	if !s.replayMu.TryLock() {
		return HighlightExportResult{}, errReplayBusy
	}
	defer s.replayMu.Unlock()
	return s.exportHighlightLocked(ctx, directory, 0)
}

// ExportHighlight exports one specific, currently usable, unexported
// highlight by ID. It never substitutes another candidate. Not found,
// already exported, outside the 60 s window or material-unavailable all
// return an error wrapping ErrHighlightUnavailable; busy returns ErrReplayBusy.
func (s *Session) ExportHighlight(ctx context.Context, id uint64, directory string) (HighlightExportResult, error) {
	if !s.replayMu.TryLock() {
		return HighlightExportResult{}, ErrReplayBusy
	}
	defer s.replayMu.Unlock()
	if id == 0 {
		return HighlightExportResult{}, fmt.Errorf("%w: highlight 0: not-found", ErrHighlightUnavailable)
	}
	return s.exportHighlightLocked(ctx, directory, id)
}

// exportHighlightLocked is the shared highlight export implementation.
// Callers hold s.replayMu once at their outermost entry point. A non-zero
// onlyID restricts the candidate list to that single record so no other
// highlight can ever be substituted.
func (s *Session) exportHighlightLocked(ctx context.Context, directory string, onlyID uint64) (HighlightExportResult, error) {
	if err := ctx.Err(); err != nil {
		return HighlightExportResult{}, err
	}
	if directory == "" {
		return HighlightExportResult{}, errors.New("empty replay destination")
	}
	if err := media.CheckReplayDestination(directory); err != nil {
		return HighlightExportResult{}, err
	}
	absDirectory, err := filepath.Abs(directory)
	if err != nil {
		return HighlightExportResult{}, err
	}
	fps, height, err := s.replayFormat()
	if err != nil {
		return HighlightExportResult{}, err
	}
	events := s.Highlights()
	if onlyID != 0 {
		var match []HighlightEvent
		for _, ev := range events {
			if ev.ID == onlyID {
				match = append(match, ev)
				break
			}
		}
		if len(match) == 0 {
			return HighlightExportResult{}, fmt.Errorf("%w: highlight %d: not-found", ErrHighlightUnavailable, onlyID)
		}
		events = match
	} else if len(events) == 0 {
		return HighlightExportResult{}, ErrNoHighlight
	}
	h := s.replay
	if h == nil {
		return HighlightExportResult{}, fmt.Errorf("%w: replay history is not available", ErrHighlightUnavailable)
	}
	heard := s.heardUpper()
	h.mu.Lock()
	at := h.at
	scenes := append([]replayScene(nil), h.scenes...)
	cuts := append([]replayCut(nil), h.cuts...)
	h.mu.Unlock()
	retention := int64(replayRetention/time.Second) * media.LiveRate
	lower := max(int64(0), heard-retention, h.pcm.First())
	if len(scenes) > 0 {
		lower = max(lower, scenes[0].start)
	}
	upper := min(heard, at, h.pcm.End())
	var reasons []string
	var primary, fallback []HighlightEvent
	for _, ev := range events {
		if ev.Kind != HighlightClimax && ev.Kind != HighlightBoomerang {
			reasons = append(reasons, fmt.Sprintf("highlight %d: unsupported kind %q", ev.ID, ev.Kind))
			continue
		}
		if ev.Exported {
			reasons = append(reasons, fmt.Sprintf("highlight %d: already-exported", ev.ID))
			continue
		}
		if ev.PeakSample < heard-retention {
			reasons = append(reasons, fmt.Sprintf("highlight %d: outside-export-window", ev.ID))
			continue
		}
		if !ev.Exportable {
			reason := ev.UnavailableReason
			if reason == "" {
				reason = "not-exportable"
			}
			if reason == "duplicate-content" {
				// The precheck only sees the newer precheck-usable instance.
				// Keep the older complete instance as a fallback: if the newer
				// snapshot turns out unusable (for example an evicted TS GOP),
				// the same-content older instance may still be exported.
				fallback = append(fallback, ev)
				continue
			}
			reasons = append(reasons, fmt.Sprintf("highlight %d: %s", ev.ID, reason))
			continue
		}
		primary = append(primary, ev)
	}
	sortCandidates := func(list []HighlightEvent) {
		sort.SliceStable(list, func(i, j int) bool {
			a, b := list[i], list[j]
			if a.Score != b.Score {
				return a.Score > b.Score
			}
			if a.PeakSample != b.PeakSample {
				return a.PeakSample > b.PeakSample
			}
			return a.ID < b.ID
		})
	}
	sortCandidates(primary)
	sortCandidates(fallback)
	// A missing snapshot only authorizes fallback for this invocation.
	// Later exports must re-evaluate the current media window.
	failed := make(map[uint64]uint64)
	candidates := append(primary, fallback...)
	if len(candidates) == 0 {
		return HighlightExportResult{}, fmt.Errorf("%w: %s", ErrHighlightUnavailable, strings.Join(reasons, "; "))
	}
	for _, ev := range candidates {
		if err := ctx.Err(); err != nil {
			return HighlightExportResult{}, err
		}
		candLower, candUpper, ok := s.highlightContinuityBounds(ev, lower, upper)
		if !ok {
			failed[ev.ID] = ev.Revision
			reasons = append(reasons, fmt.Sprintf("highlight %d: continuity segment is not available", ev.ID))
			continue
		}
		plan, reason := planHighlightExport(ev, fps, candLower, candUpper, cuts)
		if reason != "" {
			failed[ev.ID] = ev.Revision
			reasons = append(reasons, fmt.Sprintf("highlight %d: %s", ev.ID, reason))
			continue
		}
		if !s.audioRangeAllowed(plan.start, plan.end) {
			failed[ev.ID] = ev.Revision
			reasons = append(reasons, fmt.Sprintf("highlight %d: audio range or crossfade is not certified", ev.ID))
			continue
		}
		if s.opts.HighlightIncludeText && ev.Text != "" {
			plan.meta.Text = sanitizeHighlightText(ev.Text)
		}
		start, end, frames, span := plan.start, plan.end, plan.frames, plan.span
		revision := ev.Revision
		spec := replayRenderSpec{start: start, end: end, frames: frames, span: span, fps: fps, height: height,
			meta: plan.meta, markers: plan.markers, qualify: true,
			authorize: func() error {
				if replayAuthorizeHook != nil {
					replayAuthorizeHook(ev)
				}
				if !s.authorizeHighlightAfterFailures(ev.ID, revision, failed) {
					return fmt.Errorf("%w: highlight %d revision %d", errHighlightAuthorization, ev.ID, revision)
				}
				return nil
			}}
		if err := s.exportReplayLocked(ctx, spec, absDirectory); err != nil {
			switch {
			case ctx.Err() != nil:
				return HighlightExportResult{}, err
			case errors.Is(err, errReplayMaterial):
				failed[ev.ID] = ev.Revision
				reasons = append(reasons, fmt.Sprintf("highlight %d: %s", ev.ID, err.Error()))
				continue
			case errors.Is(err, errHighlightAuthorization):
				return HighlightExportResult{}, fmt.Errorf("%w: %s", ErrHighlightUnavailable, err.Error())
			default:
				return HighlightExportResult{}, err
			}
		}
		s.markHighlightExported(ev.ID, revision)
		return HighlightExportResult{ID: ev.ID, Kind: ev.Kind, Score: ev.Score,
			StartSample: start, EndSample: end, Frames: frames, Directory: absDirectory}, nil
	}
	return HighlightExportResult{}, fmt.Errorf("%w: %s", ErrHighlightUnavailable, strings.Join(reasons, "; "))
}
