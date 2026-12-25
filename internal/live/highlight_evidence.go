package live

import (
	"hash/maphash"
	"math"
	"slices"
	"strings"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/media"
)

// heardUtterance is one fully certified playback of a recognised sentence.
// Every sample is absolute output (O); timeline milliseconds (A/16) are only
// an auxiliary coordinate for evidence windows.
type heardUtterance struct {
	content  contentKey
	playback playbackKey
	caster   string
	label    string
	roomKey  string
	qual     *qualification
	official bool
	epoch    uint64
	// continuity tracks semantic continuity at certification time.
	continuity uint64
	oStart     int64
	oEnd       int64
	startMS    int64
	endMS      int64
	native     speechSpan
	text       string
	rmsDB      float64
	energy     float64
	cleanStart bool
	cleanEnd   bool
	segment    director.Segment
	// eval caches incremental evidence so unchanged inputs never recompute
	// the official curve, peer baselines or waveform checks.
	eval *utteranceEval
}

// utteranceStamp captures every input that can change the evidence or
// classification of one heard utterance. An unchanged stamp skips work.
type utteranceStamp struct {
	viewRev     uint64
	covered     bool
	covStart    int64
	covEnd      int64
	chatSig     string
	boundarySeq uint64
	heardSeq    uint64
}

type baseEvidenceKey struct {
	viewRev  uint64
	covered  bool
	covStart int64
	covEnd   int64
}

// utteranceEval caches Off and Peers evidence separately: Peers only depend
// on the content revision, Off also on official RMS coverage.
type utteranceEval struct {
	stamp   utteranceStamp
	peers   liveEvidence
	peerRev uint64
	peerOK  bool
	off     liveEvidence
	offKey  baseEvidenceKey
	offOK   bool
}

var evidenceSeed = maphash.MakeSeed()

// Cache only the evidence inputs that intersect this anchor. A new speech
// view may change the classification of the anchor or an earlier assertion
// without changing either the official curve or the peer waveform checks.
func (v *evidenceView) windowKeys(w0, w1, g0, g1 int64) (uint64, uint64) {
	var off, peers maphash.Hash
	off.SetSeed(evidenceSeed)
	peers.SetSeed(evidenceSeed)
	maphash.WriteComparable(&off, v.officialQual)
	for _, seg := range v.officialSegs {
		if seg.StartMs < g1 && seg.EndMs > g0 {
			maphash.WriteComparable(&off, [2]int64{seg.StartMs, seg.EndMs})
			off.WriteString(seg.Text)
		}
	}
	for i := range v.casters {
		ec := &v.casters[i]
		maphash.WriteComparable(&peers, ec.qual)
		maphash.WriteComparable(&peers, ec.version)
		if tr := ec.track; tr != nil && tr.lane != nil {
			maphash.WriteComparable(&peers, tr.lane.pcm)
			maphash.WriteComparable(&peers, tr.aligned(w0*16, analysisRate))
			maphash.WriteComparable(&peers, relayClock(tr))
		}
		if ec.official {
			continue
		}
		// Baselines are relative to the beginning of each overlapping
		// utterance, which can precede the three-second evidence window.
		first := w1
		for _, seg := range ec.ms {
			if seg.StartMs < w1 && seg.EndMs > w0 {
				first = min(first, seg.StartMs)
			}
		}
		if first == w1 {
			continue
		}
		for _, seg := range ec.ms {
			if seg.StartMs < w1 && seg.EndMs >= first-60000 {
				maphash.WriteComparable(&peers, [2]int64{seg.StartMs, seg.EndMs})
				maphash.WriteComparable(&peers, seg.RMSdB)
				maphash.WriteComparable(&peers, seg.IsUsable() && seg.CrossCorr < .66)
			}
		}
	}
	return off.Sum64(), peers.Sum64()
}

// nativeRangeOf returns the precise native range of a segment. Fixtures
// without native data fall back to the truncated milliseconds, widening the
// end by 15 native samples.
func nativeRangeOf(v *speechView, i int, seg director.Segment) speechSpan {
	if v != nil && i < len(v.natives) {
		if n := v.natives[i]; n.End > n.Start {
			return n
		}
	}
	return speechSpan{Start: seg.SourceStart * 16, End: seg.SourceEnd*16 + 15}
}

// locate projects a native range into output samples through a pure span of
// the same qualified source instance.
func (a *audioState) locate(q *qualification, lane, ver uint64, ns, ne int64) (*audioSpan, int64, int64) {
	if ne <= ns || a == nil {
		return nil, 0, 0
	}
	a.spanMu.RLock()
	defer a.spanMu.RUnlock()
	for i := len(a.spans) - 1; i >= 0; i-- {
		sp := &a.spans[i]
		if sp.kind != spanPure || sp.epoch != a.epoch || sp.qual != q || sp.laneEpoch != lane || sp.trackVer != ver {
			continue
		}
		t := sp.clock.tracking()
		a0 := int64(math.Floor(t.sessionSample(float64(ns)) * 3))
		a1 := int64(math.Ceil(t.sessionSample(float64(ne)) * 3))
		if o0, o1, ok := sp.contains(a0, a1); ok {
			return sp, o0, o1
		}
	}
	return nil, 0, 0
}

// certify turns newly closed utterances into heard records. A sentence only
// counts when it is a complete, cleanly bounded usable sentence, its whole
// native range lies in one pure audio span of one qualified source instance,
// on one continuous mapping, and the projected end is at or before H.
func (p *programme) certify(H int64) {
	s := p.session
	a := s.audioInit()
	if H <= 0 {
		return
	}
	backfill := H - 60*media.LiveRate
	added := false
	for _, src := range s.snapshot() {
		t := src.track.Load()
		v := src.speech.Load()
		if v == nil || t == nil || !src.accepts(t) || !t.status.EligibleForDirector() {
			continue
		}
		q := t.qualification()
		if !q.valid() {
			continue
		}
		lane := t.lane.epoch
		meta := src.meta()
		for i, seg := range v.segments {
			// Incomplete or unclearly bounded sentences never become heard
			// assertions, anchors or reversal phrases.
			if !seg.IsUsable() || !seg.CleanStart || !seg.CleanEnd || seg.EndMs <= seg.StartMs {
				continue
			}
			native := nativeRangeOf(v, i, seg)
			sp, o0, o1 := a.locate(q, lane, v.version, native.Start, native.End)
			if sp == nil || o1 > H || o1 < backfill {
				continue
			}
			pk := playbackKey{epoch: a.epoch, start: o0}
			if a.playbacks[pk] {
				continue
			}
			a.playbacks[pk] = true
			ck := contentKey{qual: q.id, lane: lane, version: v.version, start: native.Start, end: native.End}
			a.noteContent(ck)
			clock := sp.clock.tracking()
			h := heardUtterance{
				content: ck, playback: pk, caster: src.profile.ID, label: q.label, roomKey: q.roomKey,
				qual: q, official: meta.IsOfficial, epoch: a.epoch, continuity: sp.continuity,
				oStart: o0, oEnd: o1,
				startMS: clock.timeline(native.Start) / 16, endMS: (clock.timeline(native.End) + 15) / 16,
				native: native, text: seg.Text, rmsDB: seg.RMSdB, energy: seg.EnergyScore,
				cleanStart: seg.CleanStart, cleanEnd: seg.CleanEnd,
			}
			copied := seg
			copied.CasterID = src.profile.ID
			copied.StartMs, copied.EndMs = h.startMS, h.endMS
			h.segment = copied
			s.heardList = append(s.heardList, h)
			added = true
		}
	}
	if added {
		s.noteHeard()
	}
}

// evidenceCaster is one qualified source snapshot used to compute evidence.
type evidenceCaster struct {
	caster   string
	label    string
	roomKey  string
	qual     *qualification
	official bool
	version  uint64
	track    *tracking
	ms       []director.Segment
	natives  []speechSpan
	originMS int64
	stepMS   int64
	rms      []float64
}

type evidenceView struct {
	rev            uint64
	casters        []evidenceCaster
	officialID     string
	officialQual   *qualification
	officialRMS    []float64
	officialOrigin int64
	officialSegs   []director.Segment
	tracks         map[string]*tracking
}

// evidenceRevision folds every input of the marked segment snapshot into one
// value: speech revisions, source tracking versions, lane epochs and
// qualification identities/liveness. A late transcript, a relock or a
// revocation therefore invalidates the cached view and forces recomputation.
func (s *Session) evidenceRevision() uint64 {
	h := uint64(1469598103934665603)
	mix := func(v uint64) {
		h ^= v
		h *= 1099511628211
	}
	mix(s.speechRev.Load())
	for _, src := range s.snapshot() {
		id := src.profile.ID
		mix(uint64(len(id)))
		for i := 0; i < len(id); i++ {
			mix(uint64(id[i]))
		}
		if t := src.track.Load(); t != nil {
			mix(t.version)
			if t.lane != nil {
				mix(t.lane.epoch)
			}
			if a := t.permit; a != nil && a.qual != nil {
				mix(a.qual.id)
				if a.qual.alive.Load() {
					mix(1)
				} else {
					mix(2)
				}
			}
		}
		if v := src.speech.Load(); v != nil {
			mix(v.version)
			mix(uint64(len(v.segments)))
			mix(uint64(len(v.natives)))
		}
		// Raw audio becoming available makes previously unchecked waveform
		// evidence computable; a stable lane keeps this bit constant.
		if l := src.input.Load(); l != nil && l.pcm != nil {
			mix(0x9e3779b97f4a7c15)
		}
	}
	return h
}

// buildEvidenceView snapshots every qualified source with crosstalk marks
// applied to copies. Published speech views are immutable and never mutated.
// Envelope bleed marking runs always: shared official audio can be present
// even when an official transcript is missing.
func (p *programme) buildEvidenceView(rev uint64) *evidenceView {
	s := p.session
	view := &evidenceView{rev: rev, tracks: make(map[string]*tracking)}
	type span struct{ from, to int }
	var ranges []span
	var flat []director.Segment
	envelopes := make(map[string]*asr.AlignedEnvelope)
	var officialIdx = -1
	for _, src := range s.snapshot() {
		t := src.track.Load()
		v := src.speech.Load()
		if v == nil || t == nil || !src.accepts(t) || !t.status.EligibleForDirector() || v.version != t.version {
			continue
		}
		q := t.qualification()
		if !q.valid() {
			continue
		}
		meta := src.meta()
		ec := evidenceCaster{caster: src.profile.ID, label: q.label, roomKey: q.roomKey, qual: q,
			official: meta.IsOfficial, version: v.version, track: t, originMS: v.rmsOrigin / 16, stepMS: 32, rms: v.rms}
		start := len(flat)
		for i, seg := range v.segments {
			native := nativeRangeOf(v, i, seg)
			copied := seg
			copied.CasterID = src.profile.ID
			if native.End > native.Start {
				copied.StartMs = t.timeline(native.Start) / 16
				copied.EndMs = (t.timeline(native.End) + 15) / 16
			}
			ec.natives = append(ec.natives, native)
			flat = append(flat, copied)
		}
		ranges = append(ranges, span{start, len(flat)})
		envelopes[src.profile.ID] = &asr.AlignedEnvelope{CasterID: src.profile.ID, OriginMs: v.rmsOrigin / 16, StepMs: 32, Values: v.rms}
		view.tracks[src.profile.ID] = t
		if meta.IsOfficial && officialIdx < 0 {
			officialIdx = len(view.casters)
			view.officialID, view.officialQual, view.officialRMS, view.officialOrigin = src.profile.ID, q, v.rms, v.rmsOrigin/16
		}
		view.casters = append(view.casters, ec)
	}
	if len(flat) == 0 {
		return view
	}
	asr.MarkOfficialCommentaryBleed(envelopes, flat)
	if view.officialID != "" {
		asr.MarkOfficialTextOverlap(view.officialID, flat)
	}
	for i := range view.casters {
		r := ranges[i]
		view.casters[i].ms = append([]director.Segment(nil), flat[r.from:r.to]...)
		if view.casters[i].official {
			view.officialSegs = append([]director.Segment(nil), flat[r.from:r.to]...)
		}
	}
	return view
}

// refreshOfficial updates only the official RMS snapshot, which grows every
// analysis tick without changing any transcript content.
func (p *programme) refreshOfficial(view *evidenceView) {
	if view.officialID == "" {
		view.officialQual, view.officialRMS = nil, nil
		return
	}
	s := p.session
	s.mu.RLock()
	src := s.sources[view.officialID]
	s.mu.RUnlock()
	if src == nil {
		view.officialQual, view.officialRMS = nil, nil
		return
	}
	t := src.track.Load()
	v := src.speech.Load()
	if t == nil || v == nil || !src.accepts(t) || !t.status.EligibleForDirector() || v.version != t.version || !t.qualification().valid() {
		view.officialQual, view.officialRMS = nil, nil
		return
	}
	view.officialQual = t.qualification()
	view.officialRMS = v.rms
	view.officialOrigin = v.rmsOrigin / 16
}

// evidenceFor returns the cached marked view. The revision argument is kept
// for call compatibility; the effective revision also covers tracking and
// qualification identity changes, so the view is rebuilt whenever any input
// of the marked segments changes.
func (p *programme) evidenceFor(_ uint64) *evidenceView {
	rev := p.session.evidenceRevision()
	if p.evView != nil && p.evView.rev == rev {
		p.refreshOfficial(p.evView)
		return p.evView
	}
	p.evView = p.buildEvidenceView(rev)
	p.refreshOfficial(p.evView)
	return p.evView
}

func (v *evidenceView) segmentFor(h *heardUtterance) director.Segment {
	// A confirmed exclusion belongs to this playback. Evicting the ASR
	// window or re-locking the same source cannot clear it.
	if !h.segment.IsUsable() {
		return h.segment
	}
	for i := range v.casters {
		ec := &v.casters[i]
		if ec.caster != h.caster || ec.qual != h.qual || ec.version != h.nativeVersion() {
			continue
		}
		for j := range ec.natives {
			if ec.natives[j] == h.native {
				marked := ec.ms[j]
				h.segment.IsOfficialOnly = marked.IsOfficialOnly
				h.segment.IsAdOrFiller = marked.IsAdOrFiller
				return marked
			}
		}
	}
	return h.segment
}

func (h *heardUtterance) nativeVersion() uint64 { return h.content.version }

// completeSegment reports whether a segment is usable and cleanly bounded on
// both ends, the minimum requirement for an anchor, assertion or response.
func completeSegment(seg director.Segment) bool {
	return seg.IsUsable() && seg.CleanStart && seg.CleanEnd && seg.EndMs > seg.StartMs
}

// liveEvidence is the internal evidence snapshot together with the tokens
// that must stay valid for any event built from it.
type liveEvidence struct {
	ev           director.Evidence
	deps         []*qualification
	peerQuals    []*qualification
	anchorCaster string
	w0, w1       int64
}

func windowOf(centerMS int64) (int64, int64) { return centerMS - 1500, centerMS + 1500 }

// officialRmsCoverage reports the session-timeline range covered by the
// current official RMS envelope.
func officialRmsCoverage(view *evidenceView) (int64, int64, bool) {
	if view.officialID == "" || view.officialQual == nil || !view.officialQual.valid() || len(view.officialRMS) <= 20 {
		return 0, 0, false
	}
	return view.officialOrigin, view.officialOrigin + int64(len(view.officialRMS))*32, true
}

// officialEvidence computes only the Off signal on the fixed whole-second
// session grid. It never includes chat peaks.
func (p *programme) officialEvidence(view *evidenceView, centerMS int64) liveEvidence {
	out := liveEvidence{}
	w0, w1 := windowOf(centerMS)
	out.w0, out.w1 = w0, w1
	out.ev.WindowStartMs, out.ev.WindowEndMs = w0, w1
	start, end, ok := officialRmsCoverage(view)
	if !ok {
		return out
	}
	g0 := floorDiv(w0, 1000)*1000 - 30000
	g1 := ceilDiv(w1, 1000) * 1000
	if start > g0 || end < g1 {
		return out
	}
	p.session.runtime().evidenceComputes.Add(1)
	curve := director.BuildGameEnergyCurve(view.officialID, view.officialSegs, view.officialOrigin, 32, view.officialRMS, g0, g1)
	best := 0.0
	for b := range curve.Values {
		bs := g0 + int64(b)*curve.StepMs
		if bs+1000 <= w0 || bs >= w1 {
			continue
		}
		if curve.Values[b] > best {
			best = curve.Values[b]
		}
	}
	out.ev.OfficialBase = best
	out.ev.OfficialValid = best >= 0.55
	if out.ev.OfficialValid {
		out.deps = append(out.deps, view.officialQual)
	}
	return out
}

// peerEvidence computes only the Peers signal. Every counted room must show
// a >= 4 dB rise over its own prior baseline and must additionally pass the
// raw-waveform independence check against all comparable streams, including
// the official one. Two rooms echoing the same official bed are never two
// independent votes, whether or not an official transcript exists.
func (p *programme) peerEvidence(view *evidenceView, centerMS int64, anchorCaster string) liveEvidence {
	out := liveEvidence{}
	w0, w1 := windowOf(centerMS)
	out.w0, out.w1 = w0, w1
	out.ev.WindowStartMs, out.ev.WindowEndMs = w0, w1
	out.anchorCaster = anchorCaster
	p.session.runtime().evidenceComputes.Add(1)
	peerTracks := make(map[string]*tracking, len(view.tracks))
	for id, t := range view.tracks {
		if t != nil && t.lane != nil && t.lane.pcm != nil {
			peerTracks[id] = t
		}
	}
	type peer struct {
		caster string
		qual   *qualification
		rms    float64
	}
	bestByRoom := make(map[string]peer)
	for ci := range view.casters {
		ec := &view.casters[ci]
		if ec.official || ec.qual == nil || !ec.qual.valid() {
			continue
		}
		for i := range ec.ms {
			seg := &ec.ms[i]
			if !seg.IsUsable() || seg.IsOfficialOnly || seg.CrossCorr >= .66 {
				continue
			}
			if seg.EndMs <= seg.StartMs || seg.EndMs <= w0 || seg.StartMs >= w1 {
				continue
			}
			if math.IsNaN(seg.RMSdB) || math.IsInf(seg.RMSdB, 0) {
				continue
			}
			base, count := peerBaseline(ec, seg)
			if count < 5 || seg.RMSdB-base < 4 {
				continue
			}
			// Unknown, unavailable or correlated audio never passes: only an
			// explicit low-correlation measurement against every comparable
			// stream proves independence, regardless of Off validity.
			if ec.track == nil || ec.track.lane == nil || ec.track.lane.pcm == nil {
				continue
			}
			first, last := p.sharedOpening(ec.track, peerTracks, seg.StartMs, seg.EndMs)
			if first < 0 || last < 0 || math.IsNaN(first) || math.IsNaN(last) ||
				first >= .62*.62 || last >= .46*.46 {
				continue
			}
			if cur, ok := bestByRoom[ec.roomKey]; !ok || seg.RMSdB > cur.rms {
				bestByRoom[ec.roomKey] = peer{caster: ec.caster, qual: ec.qual, rms: seg.RMSdB}
			}
		}
	}
	if len(bestByRoom) >= 2 {
		for _, pr := range bestByRoom {
			out.ev.PeerRooms = append(out.ev.PeerRooms, pr.caster)
			out.peerQuals = append(out.peerQuals, pr.qual)
		}
		slices.Sort(out.ev.PeerRooms)
		out.ev.ConsensusCount = len(bestByRoom)
	}
	return out
}

// chatEvidence selects the closed M1 peak intersecting the local window. The
// peak snapshot already drops revoked qualifications.
func chatEvidence(peaks []chatScorePeak, centerMS int64) liveEvidence {
	out := liveEvidence{}
	w0, w1 := windowOf(centerMS)
	out.w0, out.w1 = w0, w1
	out.ev.WindowStartMs, out.ev.WindowEndMs = w0, w1
	var chosen *chatScorePeak
	for i := range peaks {
		pk := &peaks[i]
		if pk.timelineMS-director.ChatPeakHalfWindowMs >= w1 || pk.timelineMS+director.ChatPeakHalfWindowMs <= w0 {
			continue
		}
		if chosen == nil || len(pk.rooms) > len(chosen.rooms) ||
			len(pk.rooms) == len(chosen.rooms) && pk.messages > chosen.messages {
			chosen = pk
		}
	}
	if chosen != nil {
		out.ev.ChatRooms = len(chosen.rooms)
		out.ev.ChatMessages = chosen.messages
		for _, room := range chosen.rooms {
			out.deps = append(out.deps, room.qual)
		}
	}
	return out
}

// chatWindowSignature captures the peaks that intersect one window so a
// cached evaluation is recomputed only when its own chat inputs change.
func chatWindowSignature(peaks []chatScorePeak, centerMS int64) string {
	w0, w1 := windowOf(centerMS)
	var b strings.Builder
	for i := range peaks {
		pk := &peaks[i]
		if pk.timelineMS-director.ChatPeakHalfWindowMs >= w1 || pk.timelineMS+director.ChatPeakHalfWindowMs <= w0 {
			continue
		}
		b.WriteString(itoa64(pk.timelineMS))
		b.WriteByte(':')
		b.WriteString(itoa(pk.messages))
		b.WriteByte(':')
		b.WriteString(itoa(len(pk.rooms)))
		b.WriteByte('[')
		for _, room := range pk.rooms {
			b.WriteString(itoa(int(room.qual.id)))
			b.WriteByte('/')
			b.WriteString(itoa64(int64(room.version)))
			b.WriteByte('/')
			b.WriteString(itoa(room.count))
			b.WriteByte(',')
		}
		b.WriteByte(']')
		b.WriteByte(';')
	}
	return b.String()
}

// mergeEvidence combines signals computed from different cached components.
func mergeEvidence(base, add liveEvidence) liveEvidence {
	out := base
	out.deps = append(out.deps, add.deps...)
	out.peerQuals = append(out.peerQuals, add.peerQuals...)
	if out.w0 == 0 && out.w1 == 0 {
		out.w0, out.w1 = add.w0, add.w1
	}
	if add.ev.OfficialValid || add.ev.OfficialBase != 0 {
		out.ev.OfficialBase, out.ev.OfficialValid = add.ev.OfficialBase, add.ev.OfficialValid
	}
	if len(add.ev.PeerRooms) > 0 {
		out.ev.PeerRooms = add.ev.PeerRooms
		out.ev.ConsensusCount = add.ev.ConsensusCount
	}
	if add.ev.ChatRooms > 0 || add.ev.ChatMessages > 0 {
		out.ev.ChatRooms, out.ev.ChatMessages = add.ev.ChatRooms, add.ev.ChatMessages
	}
	return out
}

// windowEvidence computes complete evidence for one window without caching.
// It is used by planning-time reversal bonuses; the index uses the cached
// per-utterance path in updateHighlights.
func (p *programme) windowEvidence(view *evidenceView, centerMS int64, anchorCaster, cueText string, includeCue bool) liveEvidence {
	ev := mergeEvidence(p.officialEvidence(view, centerMS), p.peerEvidence(view, centerMS, anchorCaster))
	ev = mergeEvidence(ev, chatEvidence(p.session.scorePeaks(), centerMS))
	ev.anchorCaster = anchorCaster
	if includeCue && cueText != "" && director.HasHighlightCue(cueText) {
		ev.ev.HeardCue = true
	}
	return ev
}

// liveEvidence is clamped to a window when merging components.
func floorDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a < 0) != (b < 0) {
		q--
	}
	return q
}

func ceilDiv(a, b int64) int64 {
	q := a / b
	if a%b != 0 && (a > 0) == (b > 0) {
		q++
	}
	return q
}

// peerBaseline returns the median RMSdB of up to 20 prior usable sentences
// of the same source version within 60 seconds, requiring at least 5.
func peerBaseline(ec *evidenceCaster, seg *director.Segment) (float64, int) {
	var vals []float64
	for i := len(ec.ms) - 1; i >= 0 && len(vals) < 20; i-- {
		prev := &ec.ms[i]
		if prev.EndMs > seg.StartMs {
			continue
		}
		if prev.EndMs < seg.StartMs-60000 {
			break
		}
		if !prev.IsUsable() || prev.IsOfficialOnly || prev.CrossCorr >= .66 {
			continue
		}
		if math.IsNaN(prev.RMSdB) || math.IsInf(prev.RMSdB, 0) {
			continue
		}
		vals = append(vals, prev.RMSdB)
	}
	if len(vals) < 5 {
		return 0, len(vals)
	}
	slices.Sort(vals)
	return vals[len(vals)/2], len(vals)
}

// settle advances certification and the highlight index to the current
// valid heard cursor. It is called from the programme loop and from
// SyncHighlights; it never waits for future analysis.
func (p *programme) settle(force bool) {
	s := p.session
	a := s.audioInit()
	H := s.heardUpper()
	if H < a.settledH {
		H = a.settledH
	}
	rev := s.speechRev.Load()
	chatRev := s.chatRevision()
	if !force && H-a.settledH < 200*media.LiveRate/1000 && rev == a.settledRev && chatRev == a.settledChatRev {
		return
	}
	a.settledH = H
	a.settledRev = rev
	a.settledChatRev = chatRev
	p.emitHeardCuts(H)
	if p.delay > 0 {
		p.certify(H)
		p.updateHighlights(H, rev, chatRev)
		return
	}
	// Direct playback never generates or certifies new highlights. Already
	// heard metadata still converges, expires and reports revocation.
	p.convergeHighlights(H)
}

// convergeHighlights applies revocation and retention without classifying.
func (p *programme) convergeHighlights(H int64) {
	hl := p.session.highlightStateMaybe()
	if hl == nil {
		return
	}
	for _, pe := range hl.converge(H) {
		p.session.emitHighlight(pe.op, p.session.withExportState(pe.snap, H), H, pe.supersededBy)
	}
}

// emitHeardCuts fires cut_heard once when the heard cursor crosses a
// committed audio centre that was not truncated.
func (p *programme) emitHeardCuts(H int64) {
	s := p.session
	a := s.audioInit()
	if len(a.heardCuts) == 0 {
		return
	}
	keep := a.heardCuts[:0]
	for _, c := range a.heardCuts {
		if c.center <= H {
			s.event("cut_heard", "cut_id", c.cutID, "output_epoch", c.epoch, "director_reason", c.reason,
				"evidence_tags", maskTags(c.mask), "heard_samples", H)
			continue
		}
		keep = append(keep, c)
	}
	clear(a.heardCuts[len(keep):])
	a.heardCuts = keep
}

// updateHighlights converges the index and incrementally re-evaluates heard
// utterances whose inputs changed. Unchanged evaluations cost one stamp
// comparison; evidence components are cached per component key; index work
// runs once per settle and only for continuity windows that changed.
func (p *programme) updateHighlights(H int64, speechRev, chatRev uint64) {
	s := p.session
	hl := s.highlightStateInit()
	_ = chatRev
	for _, pe := range hl.converge(H) {
		s.emitHighlight(pe.op, s.withExportState(pe.snap, H), H, pe.supersededBy)
	}
	// Trim old heard utterances and drop entries whose qualification was
	// revoked: a revoked source can never rebuild index events from stale
	// heard history.
	keep := s.heardList[:0]
	for _, h := range s.heardList {
		if h.oEnd >= H-audioSpanRetention && h.qual.valid() {
			keep = append(keep, h)
		}
	}
	clear(s.heardList[len(keep):])
	s.heardList = keep
	if len(s.heardList) == 0 {
		return
	}
	a := s.audioInit()
	view := p.evidenceFor(speechRev)
	peaks := s.scorePeaks()
	covStart, covEnd, covOK := officialRmsCoverage(view)
	boundarySeq := s.contextSeq()
	heardSeq := s.heardSeq()
	desired := make(map[playbackKey][]highlightPayload)
	for i := range s.heardList {
		hb := &s.heardList[i]
		if hb.oEnd > H || hb.oEnd < H-60*media.LiveRate {
			continue
		}
		if hb.official || !hb.qual.valid() {
			continue
		}
		// A playback from before a restart belongs to its own output epoch:
		// it is never re-attributed to the post-reset programme.
		if hb.epoch != a.epoch {
			continue
		}
		midMS := (hb.startMS + hb.endMS) / 2
		w0, w1 := windowOf(midMS)
		g0 := floorDiv(w0, 1000)*1000 - 30000
		g1 := ceilDiv(w1, 1000) * 1000
		covered := covOK && covStart <= g0 && covEnd >= g1
		chatSig := chatWindowSignature(peaks, midMS)
		stamp := utteranceStamp{viewRev: view.rev, covered: covered, chatSig: chatSig,
			boundarySeq: boundarySeq, heardSeq: heardSeq}
		if covered {
			stamp.covStart, stamp.covEnd = 0, 0
		} else {
			stamp.covStart, stamp.covEnd = covStart, covEnd
		}
		if hb.eval != nil && hb.eval.stamp == stamp {
			continue
		}
		ev := hb.eval
		if ev == nil {
			ev = &utteranceEval{}
			hb.eval = ev
		}
		offRev, peerRev := view.windowKeys(w0, w1, g0, g1)
		if !ev.peerOK || ev.peerRev != peerRev {
			ev.peers = p.peerEvidence(view, midMS, hb.caster)
			ev.peerRev = peerRev
			ev.peerOK = true
		}
		// Off additionally depends on official RMS coverage of this window.
		offKey := baseEvidenceKey{viewRev: offRev, covered: covered}
		if !covered {
			offKey.covStart, offKey.covEnd = covStart, covEnd
		}
		if !ev.offOK || ev.offKey != offKey {
			ev.off = p.officialEvidence(view, midMS)
			ev.offKey = offKey
			ev.offOK = true
		}
		base := mergeEvidence(ev.off, ev.peers)
		base = mergeEvidence(base, chatEvidence(peaks, midMS))
		base.anchorCaster = hb.caster
		marked := view.segmentFor(hb)
		var list []highlightPayload
		if completeSegment(marked) {
			// Ordinary climax anchor: complete, cleanly bounded, usable.
			climaxEv := base
			climaxEv.ev.HeardCue = director.HasHighlightCue(hb.text)
			if cand, ok := director.ClassifyHighlight(marked, climaxEv.ev, nil); ok {
				list = append(list, p.candidatePayload(hb, nil, cand, climaxEv))
			}
			// Reversal: both phrases complete, same continuity and epoch, no
			// observed content boundary between them, one best assertion per
			// response.
			revEv := base
			revEv.ev.HeardCue = false
			var bestSetup *heardUtterance
			var bestCand director.Candidate
			bestGap := int64(math.MaxInt64)
			for j := range s.heardList {
				setup := &s.heardList[j]
				if setup == hb || setup.official || !setup.qual.valid() || setup.text == "" {
					continue
				}
				if setup.epoch != hb.epoch || setup.continuity != hb.continuity {
					continue
				}
				if setup.oEnd >= hb.oStart {
					continue
				}
				gapMS := (hb.oStart - setup.oEnd) * 1000 / media.LiveRate
				if gapMS < 3000 || gapMS > 25000 {
					continue
				}
				if s.contextBoundaryBetween(setup.startMS, hb.endMS) {
					continue
				}
				setupMarked := view.segmentFor(setup)
				if !completeSegment(setupMarked) {
					continue
				}
				rev, ok := director.MatchReversal(setupMarked, marked, revEv.ev)
				if !ok {
					continue
				}
				cand, ok := director.ClassifyHighlight(marked, revEv.ev, &rev)
				if !ok {
					continue
				}
				if betterReversalMatch(&bestSetup, &bestCand, bestGap, setup, cand, rev.GapMs) {
					bestCand, bestGap = cand, rev.GapMs
				}
			}
			if bestSetup != nil {
				list = append(list, p.candidatePayload(hb, bestSetup, bestCand, revEv))
			}
		}
		ev.stamp = stamp
		desired[hb.playback] = list
	}
	for _, pe := range hl.syncPlaybacks(desired) {
		s.emitHighlight(pe.op, s.withExportState(pe.snap, H), H, pe.supersededBy)
	}
}

// betterReversalMatch keeps the single best matching assertion for one
// response: highest score, then shortest gap, then smallest sentence key.
func betterReversalMatch(bestSetup **heardUtterance, best *director.Candidate, bestGap int64,
	setup *heardUtterance, cand director.Candidate, gap int64) bool {
	take := false
	switch {
	case *bestSetup == nil:
		take = true
	case cand.Score != best.Score:
		take = cand.Score > best.Score
	case gap != bestGap:
		take = gap < bestGap
	default:
		take = reversalKey(cand) < reversalKey(*best)
	}
	if take {
		*bestSetup = setup
	}
	return take
}

func reversalKey(c director.Candidate) string {
	if c.Reversal != nil {
		return c.Reversal.SetupKey + "->" + c.Reversal.PayoffKey
	}
	return c.Key
}

// candidatePayload builds the immutable candidate record for one playback.
func (p *programme) candidatePayload(hb, setup *heardUtterance, cand director.Candidate, ev liveEvidence) highlightPayload {
	hl := p.session.highlightStateInit()
	kind := cand.Kind
	peak := (hb.oStart + hb.oEnd) / 2
	coreStart, coreEnd := hb.oStart, hb.oEnd
	var sets, pays *HighlightPhrase
	casters := []string{hb.label}
	deps := append([]*qualification{hb.qual}, ev.deps...)
	deps = append(deps, ev.peerQuals...)
	content := kind + "|" + itoa64(int64(hb.content.qual)) + "|" + itoa64(int64(hb.content.lane)) + "|" + itoa64(int64(hb.content.version)) + "|" + itoa64(hb.content.start) + "|" + itoa64(hb.content.end)
	if setup != nil {
		coreStart, coreEnd = setup.oStart, hb.oEnd
		sets = &HighlightPhrase{Caster: setup.label, StartSample: setup.oStart, EndSample: setup.oEnd}
		pays = &HighlightPhrase{Caster: hb.label, StartSample: hb.oStart, EndSample: hb.oEnd}
		casters = []string{setup.label, hb.label}
		deps = append(deps, setup.qual)
		content = kind + "|" + itoa64(int64(setup.content.qual)) + "|" + itoa64(int64(setup.content.lane)) + "|" + itoa64(int64(setup.content.version)) + ":" + itoa64(setup.content.start) + ":" + itoa64(setup.content.end) +
			"|" + itoa64(int64(hb.content.qual)) + "|" + itoa64(int64(hb.content.lane)) + "|" + itoa64(int64(hb.content.version)) + ":" + itoa64(hb.content.start) + ":" + itoa64(hb.content.end)
	}
	var start, end int64
	if setup != nil {
		start = setup.oStart - 2*media.LiveRate
		end = hb.oEnd + 3*media.LiveRate
	} else {
		start = peak - 12*media.LiveRate
		end = peak + 8*media.LiveRate
		if coreStart < start {
			start = coreStart
		}
		if coreEnd > end {
			end = coreEnd
		}
	}
	if start < 0 {
		start = 0
	}
	text := ""
	if hl != nil && hl.include {
		text = sanitizeHighlightText(hb.text)
	}
	ident := kind + "|" + content + "|" + itoa64(int64(hb.playback.epoch)) + "|" + itoa64(hb.playback.start)
	return highlightPayload{key: hb.playback, ident: ident, qualID: hb.content.qual, content: content, kind: kind,
		score: cand.Score, peak: peak, coreStart: coreStart, coreEnd: coreEnd, start: start, end: end,
		epoch: hb.epoch, continuity: hb.continuity, tags: sortedTags(cand.Tags), casters: casters,
		setup: sets, payoff: pays, deps: dedupeQuals(deps), text: text}
}

func dedupeQuals(in []*qualification) []*qualification {
	out := in[:0]
	for _, q := range in {
		if q == nil {
			continue
		}
		dup := false
		for _, seen := range out {
			if seen == q {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, q)
		}
	}
	return append([]*qualification(nil), out...)
}
