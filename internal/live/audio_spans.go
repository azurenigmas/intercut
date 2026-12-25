package live

import (
	"math"
	"sync"

	"github.com/azurenigmas/intercut/internal/media"
)

// audioSpan is one rendered region of the programme output in absolute
// output samples (O). Pure spans carry a continuous mapping to the aligned
// 48 kHz session timeline (A) of exactly one qualified source instance:
// A = a0 + (O - o0). Everything that is not a certified pure read (zero
// fill, recovery ramp, crossfade) is recorded as a non-certifiable span and
// also breaks semantic continuity unless it is an ordinary speaker cut.
type audioKind uint8

const (
	spanPure audioKind = iota
	spanMissing
	spanRamp
	spanFade
)

type clockSnap struct {
	at     int64
	offset float64
	drift  float64
}

func snapOf(t *tracking) clockSnap {
	if t == nil {
		return clockSnap{}
	}
	return clockSnap{at: t.at, offset: t.offset, drift: t.drift}
}

func (c clockSnap) tracking() *tracking {
	return &tracking{at: c.at, offset: c.offset, drift: c.drift}
}

func floorFloat(v float64) float64 { return math.Floor(v) }
func ceilFloat(v float64) float64  { return math.Ceil(v) }

type audioSpan struct {
	kind  audioKind
	o0    int64
	o1    int64
	a0    int64
	clock clockSnap

	caster     string
	label      string
	roomKey    string
	qual       *qualification
	laneEpoch  uint64
	trackVer   uint64
	runID      uint64
	epoch      uint64
	continuity uint64
	cutID      uint64

	// Outgoing side of a crossfade, retained for revocation checks.
	other      *qualification
	otherCast  string
	otherLane  uint64
	otherVer   uint64
	otherCutID uint64
}

// audioSpanRetention keeps enough rendered history to certify late ASR
// results (60 s backfill), replay prechecks and export window checks.
const audioSpanRetention = 150 * media.LiveRate

// contains reports whether the aligned range [a0,a1) maps entirely inside
// this pure span, returning the projected output range.
func (sp *audioSpan) contains(a0, a1 int64) (int64, int64, bool) {
	if sp.kind != spanPure || sp.qual == nil || a1 <= a0 {
		return 0, 0, false
	}
	o0 := sp.o0 + (a0 - sp.a0)
	o1 := sp.o0 + (a1 - sp.a0)
	if o0 < sp.o0 || o1 > sp.o1 {
		return 0, 0, false
	}
	return o0, o1, true
}

// mapNative projects a native 16 kHz half-open range to output samples using
// the frozen clock of this span. The start is floored and the end rounded up.
func (sp *audioSpan) mapNative(start, end int64) (int64, int64) {
	t := sp.clock.tracking()
	a0 := int64(floorFloat(t.sessionSample(float64(start)) * 3))
	a1 := int64(ceilFloat(t.sessionSample(float64(end)) * 3))
	return sp.o0 + (a0 - sp.a0), sp.o0 + (a1 - sp.a0)
}

// pendingCut waits for the heard cursor to cross its audio centre.
type pendingCut struct {
	cutID  uint64
	center int64
	epoch  uint64
	reason string
	mask   uint32
}

type playbackKey struct {
	epoch uint64
	start int64
}

type contentKey struct {
	qual    uint64
	lane    uint64
	version uint64
	start   int64
	end     int64
}

type audioState struct {
	// spanMu guards the span table against short queries from presentation
	// and export goroutines. The programme goroutine alone mutates it.
	spanMu         sync.RWMutex
	spans          []audioSpan
	continuity     uint64
	epoch          uint64
	nextCut        uint64
	heardCuts      []pendingCut
	content        map[contentKey]bool
	contentOrder   []contentKey
	playbacks      map[playbackKey]bool
	settledH       int64
	settledRev     uint64
	settledChatRev uint64
	lastCutID      uint64
}

// audioInit returns the session audio state. It is only mutated by the
// programme goroutine and survives resetOutput.
func (s *Session) audioInit() *audioState {
	if s.audio == nil {
		s.audio = &audioState{epoch: 1, continuity: 1, content: make(map[contentKey]bool), playbacks: make(map[playbackKey]bool)}
	}
	return s.audio
}

func (a *audioState) nextCutID() uint64 {
	a.nextCut++
	a.lastCutID = a.nextCut
	return a.nextCut
}

// breaksContinuity reports whether a transition boundary ends the semantic
// continuity of the programme. Ordinary automatic speaker changes and
// same-source continuation keep one continuity id.
func breaksContinuity(mode string) bool {
	switch mode {
	case "mpc", "start":
		return false
	default:
		return true
	}
}

// noteContent remembers a certified content identity with a bounded FIFO so
// long sessions never retain an unbounded de-duplication set.
func (a *audioState) noteContent(ck contentKey) {
	const maxContent = 1024
	if a.content == nil {
		a.content = make(map[contentKey]bool)
	}
	if !a.content[ck] {
		a.content[ck] = true
		a.contentOrder = append(a.contentOrder, ck)
	}
	for len(a.contentOrder) > maxContent {
		old := a.contentOrder[0]
		a.contentOrder = a.contentOrder[1:]
		if len(a.contentOrder) == 0 {
			a.contentOrder = nil
		}
		delete(a.content, old)
	}
}

// pruneMapsLocked bounds the playback and content de-duplication maps to the
// retained output window.
func (a *audioState) pruneMapsLocked(keep int64) {
	for key := range a.playbacks {
		if key.start < keep {
			delete(a.playbacks, key)
		}
	}
	if n := len(a.contentOrder); n > 0 {
		cut := 0
		for cut < n && len(a.contentOrder)-cut > 1024 {
			cut++
		}
		if cut > 0 {
			for _, ck := range a.contentOrder[:cut] {
				delete(a.content, ck)
			}
			a.contentOrder = append([]contentKey(nil), a.contentOrder[cut:]...)
		}
	}
}

func (a *audioState) trim() {
	if len(a.spans) == 0 {
		return
	}
	last := a.spans[len(a.spans)-1].o1
	keep := last - audioSpanRetention
	a.pruneMapsLocked(keep)
	if keep <= 0 || a.spans[0].o1 > keep {
		return
	}
	cut := 0
	for cut < len(a.spans) && a.spans[cut].o1 <= keep {
		cut++
	}
	if cut > 0 {
		a.spans = append(a.spans[:0], a.spans[cut:]...)
	}
}

// appendBreak records a non-certifiable region. A break always terminates
// semantic continuity so later utterances can never pair across it.
func (a *audioState) appendBreak(kind audioKind, o0, o1 int64) {
	if o1 <= o0 {
		return
	}
	a.spanMu.Lock()
	defer a.spanMu.Unlock()
	n := len(a.spans)
	if n > 0 && a.spans[n-1].kind == kind && a.spans[n-1].o1 == o0 && a.spans[n-1].epoch == a.epoch {
		a.spans[n-1].o1 = o1
		return
	}
	if n > 0 && (a.spans[n-1].kind == spanPure || a.spans[n-1].kind == spanFade) {
		a.continuity++
	}
	a.spans = append(a.spans, audioSpan{kind: kind, o0: o0, o1: o1, epoch: a.epoch, continuity: a.continuity, cutID: a.lastCutID})
	a.trim()
}

// appendPure records a successful, unmodified decoded block from one slot.
func (a *audioState) appendPure(sp audioSpan) {
	a.spanMu.Lock()
	defer a.spanMu.Unlock()
	sp.kind = spanPure
	sp.epoch = a.epoch
	sp.continuity = a.continuity
	sp.cutID = a.lastCutID
	n := len(a.spans)
	if n > 0 {
		last := &a.spans[n-1]
		declared := last.a0 + (sp.o0 - last.o0)
		// Adjacent blocks of the same frozen mapping merge into one span.
		// Drift only affects the native clock. A and O advance one for one.
		if last.kind == spanPure && last.o1 == sp.o0 && sp.a0 == declared &&
			last.epoch == sp.epoch && last.continuity == sp.continuity &&
			last.qual == sp.qual && last.caster == sp.caster && last.laneEpoch == sp.laneEpoch &&
			last.trackVer == sp.trackVer && last.runID == sp.runID && last.clock == sp.clock {
			last.o1 = sp.o1
			a.trim()
			return
		}
		if last.o1 > sp.o0 {
			// Never keep overlapping pure spans: a truncated or duplicated
			// mapping cannot certify a full utterance.
			return
		}
	}
	// A pure block following a crossfade of an ordinary cut continues the
	// same continuity, which is what allows a claim and its reply to pair.
	a.spans = append(a.spans, sp)
	a.trim()
}

// recordSplice records the crossfade window of a committed cut. Both sides
// stay attached so a later revocation of either side is visible.
func (p *programme) recordSplice(n *transition, fadeO int64) {
	if p.delay == 0 {
		return
	}
	a := p.session.audioInit()
	a.spanMu.Lock()
	defer a.spanMu.Unlock()
	if breaksContinuity(n.mode) {
		a.continuity++
	}
	old := p.active.track
	sp := audioSpan{kind: spanFade, o0: fadeO, o1: fadeO + media.LiveFade, epoch: a.epoch, continuity: a.continuity, cutID: n.cutID, otherCutID: n.cutID}
	sp.caster = p.active.source.profile.ID
	sp.qual = old.qualification()
	sp.laneEpoch = old.lane.epoch
	sp.trackVer = old.version
	sp.other = n.track.qualification()
	sp.otherCast = n.source.profile.ID
	sp.otherLane = n.track.lane.epoch
	sp.otherVer = n.track.version
	k := len(a.spans)
	if k > 0 && a.spans[k-1].kind == spanFade && a.spans[k-1].o1 == sp.o0 &&
		a.spans[k-1].qual == sp.qual && a.spans[k-1].other == sp.other && a.spans[k-1].continuity == sp.continuity {
		a.spans[k-1].o1 = sp.o1
		a.spans[k-1].cutID, a.spans[k-1].otherCutID = sp.cutID, sp.otherCutID
		a.trim()
		return
	}
	a.spans = append(a.spans, sp)
	a.trim()
}

// truncate drops every rendered span at or beyond the given output sample,
// which is what dropLookahead does to the unpublished tail.
func (a *audioState) truncate(at int64) {
	a.spanMu.Lock()
	defer a.spanMu.Unlock()
	a.truncateLocked(at)
}

func (a *audioState) truncateLocked(at int64) {
	keep := a.spans[:0]
	for _, sp := range a.spans {
		if sp.o0 >= at {
			continue
		}
		if sp.o1 > at {
			sp.o1 = at
		}
		keep = append(keep, sp)
	}
	clear(a.spans[len(keep):])
	a.spans = keep
	cuts := a.heardCuts[:0]
	for _, c := range a.heardCuts {
		if c.center < at {
			cuts = append(cuts, c)
		}
	}
	clear(a.heardCuts[len(cuts):])
	a.heardCuts = cuts
	if a.settledH > at {
		a.settledH = at
	}
}

// reset starts a new output epoch at the heard boundary. Already heard
// history stays valid; everything from `at` on belongs to a fresh
// continuity and can never pair with the old one.
func (a *audioState) reset(at int64) {
	a.truncate(at)
	a.spanMu.Lock()
	a.epoch++
	a.continuity++
	a.spanMu.Unlock()
	a.settledH = at
	a.settledRev = 0
}

// audioRangeAllowed reports whether [from, to) contains only continuous
// pure audio and ordinary crossfades of still valid qualifications. Missing,
// ramped or revoked regions abort a pending export authorisation.
func (s *Session) audioRangeAllowed(from, to int64) bool {
	a := s.audio
	if a == nil {
		return false
	}
	if to <= from {
		return false
	}
	a.spanMu.RLock()
	defer a.spanMu.RUnlock()
	cursor := from
	for i := range a.spans {
		sp := &a.spans[i]
		if sp.o1 <= from || sp.o0 >= to {
			continue
		}
		if sp.o0 > cursor {
			// A hole inside the range cannot be certified or exported.
			return false
		}
		switch sp.kind {
		case spanPure:
			if !sp.qual.valid() {
				return false
			}
		case spanFade:
			if !sp.qual.valid() || !sp.other.valid() {
				return false
			}
		default:
			return false
		}
		if sp.o1 > cursor {
			cursor = sp.o1
		}
	}
	return cursor >= to
}

// recordBlock records one rendered programme block. Called from the
// programme goroutine immediately before the block is pushed.
func (p *programme) recordBlock(ok, touched bool, cursor, size int64) {
	if p.delay == 0 || p.active == nil {
		return
	}
	s := p.session
	a := s.audioInit()
	o := p.rendered
	if !ok || touched {
		p.semanticEntry = cursor + size
	}
	if !ok {
		a.appendBreak(spanMissing, o, o+size)
		return
	}
	if touched {
		a.appendBreak(spanRamp, o, o+size)
		return
	}
	t := p.active.track
	src := p.active.source
	meta := src.meta()
	sp := audioSpan{
		o0: o, o1: o + size,
		// cursor is already on the session clock. Only read() needs
		// the native offset. Certification inverts that clock once.
		a0:     cursor,
		clock:  snapOf(t),
		caster: src.profile.ID, roomKey: meta.Key(), qual: t.qualification(),
		laneEpoch: t.lane.epoch, trackVer: t.version, runID: s.runID,
	}
	if q := t.qualification(); q != nil {
		sp.label, sp.roomKey = q.label, q.roomKey
	}
	a.appendPure(sp)
}
