package live

import (
	"slices"
	"sort"
	"strings"

	"github.com/azurenigmas/intercut/internal/media"
)

// highlightSnapshot is a value copy of the published state of one cluster.
type highlightSnapshot struct {
	id, revision uint64
	kind         string
	score        float64
	epoch        uint64
	continuity   uint64
	peak         int64
	coreStart    int64
	coreEnd      int64
	start        int64
	end          int64
	tags         []string
	casters      []string
	exported     bool
	exportable   bool
	unavailable  string
	setup        *HighlightPhrase
	payoff       *HighlightPhrase
	text         string
	content      string
}

func (c highlightSnapshot) event(runID uint64) HighlightEvent {
	return HighlightEvent{RunID: runID, ID: c.id, Revision: c.revision, Kind: c.kind, OutputEpoch: c.epoch,
		ContinuityID: c.continuity, PeakSample: c.peak, CoreStartSample: c.coreStart, CoreEndSample: c.coreEnd,
		StartSample: c.start, EndSample: c.end, Score: c.score,
		EvidenceTags: append([]string(nil), c.tags...), Casters: append([]string(nil), c.casters...),
		Exported: c.exported, Exportable: c.exportable, UnavailableReason: c.unavailable,
		Setup: clonePhrase(c.setup), Payoff: clonePhrase(c.payoff), Text: c.text}
}

func clonePhrase(p *HighlightPhrase) *HighlightPhrase {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// highlightPayload is one certified candidate at one actual playback.
type highlightPayload struct {
	key        playbackKey
	ident      string
	qualID     uint64
	content    string
	kind       string
	score      float64
	peak       int64
	coreStart  int64
	coreEnd    int64
	start      int64
	end        int64
	epoch      uint64
	continuity uint64
	tags       []string
	casters    []string
	setup      *HighlightPhrase
	payoff     *HighlightPhrase
	deps       []*qualification
	text       string
}

// rank returns true when a should represent the cluster over b. A complete
// reversal wins first, then higher score, earlier peak and smaller key.
func (a *highlightPayload) rank(b *highlightPayload) bool {
	ra, rb := a.kind == HighlightBoomerang, b.kind == HighlightBoomerang
	if ra != rb {
		return ra
	}
	if a.score != b.score {
		return a.score > b.score
	}
	if a.peak != b.peak {
		return a.peak < b.peak
	}
	if a.key.epoch != b.key.epoch {
		return a.key.epoch < b.key.epoch
	}
	if a.key.start != b.key.start {
		return a.key.start < b.key.start
	}
	return a.ident < b.ident
}

func (a *highlightPayload) alive() bool {
	for _, q := range a.deps {
		if !q.valid() {
			return false
		}
	}
	return true
}

func (a *highlightPayload) clone() *highlightPayload {
	out := *a
	out.tags = append([]string(nil), a.tags...)
	out.casters = append([]string(nil), a.casters...)
	out.setup, out.payoff = clonePhrase(a.setup), clonePhrase(a.payoff)
	out.deps = append([]*qualification(nil), a.deps...)
	return &out
}

func phraseEqual(a, b *HighlightPhrase) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// payloadEqual reports whether two candidate records expose identical data,
// so a recomputation with unchanged inputs never triggers index work.
func payloadEqual(a, b *highlightPayload) bool {
	if a.key != b.key || a.ident != b.ident || a.qualID != b.qualID || a.content != b.content ||
		a.kind != b.kind || a.score != b.score || a.peak != b.peak || a.coreStart != b.coreStart ||
		a.coreEnd != b.coreEnd || a.start != b.start || a.end != b.end || a.epoch != b.epoch ||
		a.continuity != b.continuity || a.text != b.text {
		return false
	}
	if !slices.Equal(a.tags, b.tags) || !slices.Equal(a.casters, b.casters) {
		return false
	}
	if !phraseEqual(a.setup, b.setup) || !phraseEqual(a.payoff, b.payoff) {
		return false
	}
	if len(a.deps) != len(b.deps) {
		return false
	}
	for i := range a.deps {
		if a.deps[i] != b.deps[i] {
			return false
		}
	}
	return true
}

type highlightCluster struct {
	id          uint64
	revision    uint64
	members     []*highlightPayload // deterministic: peak asc, then stable identity
	rep         int
	exported    bool
	frozenIdent string
	signature   string
}

func (c *highlightCluster) snapshot(revision uint64, includeText bool) highlightSnapshot {
	m := c.members[c.rep]
	s := highlightSnapshot{id: c.id, revision: revision, kind: m.kind, score: m.score, epoch: m.epoch,
		continuity: m.continuity, peak: m.peak, coreStart: m.coreStart, coreEnd: m.coreEnd,
		start: m.start, end: m.end, tags: append([]string(nil), m.tags...),
		casters: append([]string(nil), m.casters...), exported: c.exported,
		setup: clonePhrase(m.setup), payoff: clonePhrase(m.payoff), content: m.content}
	if includeText {
		s.text = m.text
	}
	return s
}

// signatureOf captures every exposed value of the representative so an
// unchanged recomputation never produces another log record.
func (c *highlightCluster) signatureOf() string {
	m := c.members[c.rep]
	var b strings.Builder
	b.WriteString(m.kind)
	b.WriteByte('|')
	b.WriteString(ftoa(m.score))
	b.WriteByte('|')
	b.WriteString(itoa64(m.peak))
	b.WriteByte('|')
	b.WriteString(itoa64(m.coreStart))
	b.WriteByte('|')
	b.WriteString(itoa64(m.coreEnd))
	b.WriteByte('|')
	b.WriteString(itoa64(m.start))
	b.WriteByte('|')
	b.WriteString(itoa64(m.end))
	b.WriteByte('|')
	b.WriteString(strings.Join(m.tags, ","))
	b.WriteByte('|')
	b.WriteString(strings.Join(m.casters, ","))
	b.WriteByte('|')
	b.WriteString(m.text)
	b.WriteByte('|')
	b.WriteString(itoa64(int64(m.epoch)))
	b.WriteByte('|')
	b.WriteString(itoa64(int64(m.continuity)))
	return b.String()
}

func (c *highlightCluster) selectRepresentative() {
	if c.frozenIdent != "" {
		for i, m := range c.members {
			if m.ident == c.frozenIdent {
				c.rep = i
				return
			}
		}
		c.frozenIdent = ""
	}
	best := 0
	for i := 1; i < len(c.members); i++ {
		if c.members[i].rank(c.members[best]) {
			best = i
		}
	}
	c.rep = best
}

type continuityKey struct{ epoch, continuity uint64 }

func clusterKey(c *highlightCluster) continuityKey {
	if len(c.members) == 0 {
		return continuityKey{}
	}
	return continuityKey{epoch: c.members[0].epoch, continuity: c.members[0].continuity}
}

func (hl *highlightState) findLocked(id uint64) *highlightCluster {
	for _, c := range hl.clusters {
		if c.id == id {
			return c
		}
	}
	return nil
}

func (hl *highlightState) depsAlive(c *highlightCluster) bool {
	return c.rep < len(c.members) && c.members[c.rep].alive()
}

// isExportedContent reports whether the content identity was already
// delivered by a successful export during its retention window.
func (hl *highlightState) isExportedContent(content string) bool {
	if content == "" {
		return false
	}
	hl.mu.Lock()
	defer hl.mu.Unlock()
	_, ok := hl.exportedContent[content]
	return ok
}

// snapshots returns value copies of every live cluster, newest revision.
func (hl *highlightState) snapshots() []highlightSnapshot {
	hl.mu.Lock()
	defer hl.mu.Unlock()
	out := make([]highlightSnapshot, 0, len(hl.clusters))
	for _, c := range hl.clusters {
		// Queries check the qualification tokens immediately; revocation is
		// not allowed to wait for the programme thread to converge.
		if !hl.depsAlive(c) {
			continue
		}
		out = append(out, c.snapshot(c.revision, hl.include))
	}
	return out
}

// pendingEmit is one log record computed under the short index lock.
type pendingEmit struct {
	op           string
	snap         highlightSnapshot
	supersededBy uint64
}

func (hl *highlightState) ensureMapsLocked() {
	if hl.cands == nil {
		hl.cands = make(map[string]*highlightPayload)
	}
	if hl.seenPlay == nil {
		hl.seenPlay = make(map[playbackKey]bool)
	}
	if hl.contentSeen == nil {
		hl.contentSeen = make(map[string]int64)
	}
}

// recordCountsLocked updates candidate and reversal counters for a newly
// inserted candidate. Distinct evidence for the same playback key never
// increments the candidate count.
func (hl *highlightState) recordCountsLocked(p *highlightPayload) {
	if !hl.seenPlay[p.key] {
		hl.seenPlay[p.key] = true
		hl.summary.CandidateCount++
	}
	if p.kind == HighlightBoomerang {
		if _, seen := hl.contentSeen[p.content]; !seen {
			hl.contentSeen[p.content] = p.peak
			hl.summary.ReversalCount++
		}
	}
}

// submit records one certified candidate. It is kept for direct unit use;
// the programme path batches changes through syncPlaybacks.
func (hl *highlightState) submit(p highlightPayload) []pendingEmit {
	hl.mu.Lock()
	defer hl.mu.Unlock()
	hl.ensureMapsLocked()
	if old, ok := hl.cands[p.ident]; ok && payloadEqual(old, &p) {
		return nil
	}
	return hl.applyLocked([]highlightPayload{p}, nil, nil)
}

// syncPlaybacks replaces the candidate set of every listed playback key in
// one batch. Candidates that no longer qualify are retracted; identical
// recomputations cause no index work at all.
func (hl *highlightState) syncPlaybacks(desired map[playbackKey][]highlightPayload) []pendingEmit {
	if len(desired) == 0 {
		return nil
	}
	hl.mu.Lock()
	defer hl.mu.Unlock()
	hl.ensureMapsLocked()
	wanted := make(map[string]bool)
	var set []highlightPayload
	for _, list := range desired {
		for _, p := range list {
			wanted[p.ident] = true
			set = append(set, p)
		}
	}
	causes := make(map[string]string)
	var remove []string
	for ident, old := range hl.cands {
		if _, tracked := desired[old.key]; !tracked {
			continue
		}
		if wanted[ident] {
			continue
		}
		remove = append(remove, ident)
		causes[ident] = "revoke"
	}
	return hl.applyLocked(set, remove, causes)
}

func (hl *highlightState) applyLocked(set []highlightPayload, remove []string, causes map[string]string) []pendingEmit {
	dirty := make(map[continuityKey]bool)
	changed := false
	for i := range set {
		p := set[i]
		if old, ok := hl.cands[p.ident]; ok {
			if payloadEqual(old, &p) {
				continue
			}
			dirty[continuityKey{epoch: old.epoch, continuity: old.continuity}] = true
		}
		cp := p.clone()
		hl.cands[cp.ident] = cp
		dirty[continuityKey{epoch: cp.epoch, continuity: cp.continuity}] = true
		changed = true
		hl.recordCountsLocked(cp)
	}
	for _, ident := range remove {
		old, ok := hl.cands[ident]
		if !ok {
			continue
		}
		dirty[continuityKey{epoch: old.epoch, continuity: old.continuity}] = true
		delete(hl.cands, ident)
		changed = true
	}
	if !changed {
		return nil
	}
	return hl.reclusterDirtyLocked(dirty, causes)
}

// pruneLocked removes candidates that lost their qualifications or passed
// the retention window, and bounds every de-duplication map.
func (hl *highlightState) pruneLocked(H int64, dirty map[continuityKey]bool) map[string]string {
	causes := make(map[string]string)
	keep := H - highlightRetention
	remove := func(ident string, p *highlightPayload, cause string) {
		dirty[continuityKey{epoch: p.epoch, continuity: p.continuity}] = true
		causes[ident] = cause
		delete(hl.cands, ident)
	}
	for ident, p := range hl.cands {
		if !p.alive() {
			remove(ident, p, "revoke")
			continue
		}
		if p.peak < keep {
			remove(ident, p, "expire")
		}
	}
	for key := range hl.seenPlay {
		if key.start < keep {
			delete(hl.seenPlay, key)
		}
	}
	for content, peak := range hl.contentSeen {
		if peak < keep {
			delete(hl.contentSeen, content)
		}
	}
	for content, peak := range hl.exportedContent {
		if peak > 0 && peak < keep {
			delete(hl.exportedContent, content)
		}
	}
	for id, a := range hl.auth {
		// Authorizations survive a revocation that happens after the
		// authorization decision so the delivered snapshot can still be
		// recorded, but they expire with the retention window and are
		// dropped when the event revision moved on.
		if a.peak > 0 && a.peak < keep {
			delete(hl.auth, id)
			continue
		}
		if c := hl.findLocked(id); c != nil && c.revision != a.revision {
			delete(hl.auth, id)
		}
	}
	// Defensive bounds: retention normally keeps these sets small.
	const maxMapEntries = 1024
	for len(hl.exportedContent) > maxMapEntries {
		oldest, oldestPeak := "", int64(0)
		for content, peak := range hl.exportedContent {
			if oldest == "" || peak < oldestPeak {
				oldest, oldestPeak = content, peak
			}
		}
		delete(hl.exportedContent, oldest)
	}
	for len(hl.cands) > maxMapEntries {
		evict, evictPeak := "", int64(0)
		var evictP *highlightPayload
		for ident, p := range hl.cands {
			if evict == "" || p.peak < evictPeak {
				evict, evictPeak, evictP = ident, p.peak, p
			}
		}
		remove(evict, evictP, "expire")
	}
	for len(hl.seenPlay) > 4096 {
		for key := range hl.seenPlay {
			delete(hl.seenPlay, key)
			if len(hl.seenPlay) <= 4096 {
				break
			}
		}
	}
	for len(hl.contentSeen) > maxMapEntries {
		for content := range hl.contentSeen {
			delete(hl.contentSeen, content)
			if len(hl.contentSeen) <= maxMapEntries {
				break
			}
		}
	}
	return causes
}

// reclusterLocked rebuilds every continuity from scratch. Used by converge
// helpers and direct unit tests; the programme path uses the incremental
// dirty-key rebuild below.
func (hl *highlightState) reclusterLocked(causes map[string]string) []pendingEmit {
	dirty := make(map[continuityKey]bool)
	for _, c := range hl.clusters {
		dirty[clusterKey(c)] = true
	}
	for _, p := range hl.cands {
		dirty[continuityKey{epoch: p.epoch, continuity: p.continuity}] = true
	}
	return hl.reclusterDirtyLocked(dirty, causes)
}

// reclusterDirtyLocked rebuilds only the continuity windows that changed.
// Within one continuity candidates are ordered by epoch, continuity, peak and
// stable identity, so a late candidate can only shift its own contiguous 8
// second window; adjacent clusters never chain into an unbounded group.
// Existing cluster IDs are preserved by matching old heads, exported
// representatives stay frozen, and any old cluster that loses its identity
// emits a terminal record.
func (hl *highlightState) reclusterDirtyLocked(dirty map[continuityKey]bool, causes map[string]string) []pendingEmit {
	if len(dirty) == 0 {
		return nil
	}
	oldByKey := make(map[continuityKey][]*highlightCluster)
	newClusters := make([]*highlightCluster, 0, len(hl.clusters))
	for _, c := range hl.clusters {
		k := clusterKey(c)
		if dirty[k] {
			oldByKey[k] = append(oldByKey[k], c)
			continue
		}
		newClusters = append(newClusters, c)
	}
	byKey := make(map[continuityKey][]*highlightPayload)
	for _, p := range hl.cands {
		k := continuityKey{epoch: p.epoch, continuity: p.continuity}
		if dirty[k] {
			byKey[k] = append(byKey[k], p)
		}
	}
	keys := make([]continuityKey, 0, len(dirty))
	for k := range dirty {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].epoch != keys[j].epoch {
			return keys[i].epoch < keys[j].epoch
		}
		return keys[i].continuity < keys[j].continuity
	})
	type group struct {
		members   []*highlightPayload
		firstPeak int64
	}
	var ops []pendingEmit
	reused := make(map[uint64]bool)
	superseded := make(map[uint64]uint64)
	for _, k := range keys {
		items := byKey[k]
		sort.Slice(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if a.peak != b.peak {
				return a.peak < b.peak
			}
			return a.ident < b.ident
		})
		var groups []*group
		for _, p := range items {
			if n := len(groups); n > 0 && p.peak-groups[n-1].firstPeak <= highlightMergeSamples {
				groups[n-1].members = append(groups[n-1].members, p)
				continue
			}
			groups = append(groups, &group{members: []*highlightPayload{p}, firstPeak: p.peak})
		}
		oldClusters := oldByKey[k]
		groupOf := make(map[string]int, len(items))
		for gi, g := range groups {
			for _, m := range g.members {
				groupOf[m.ident] = gi
			}
		}
		// An existing cluster owns the group that contains its head member.
		ownedBy := make(map[int]*highlightCluster)
		for _, oc := range oldClusters {
			if len(oc.members) == 0 {
				continue
			}
			if gi, ok := groupOf[oc.members[0].ident]; ok {
				if prev := ownedBy[gi]; prev == nil || oc.id < prev.id {
					ownedBy[gi] = oc
				}
			}
		}
		eligible := make(map[int][]*highlightCluster)
		for _, oc := range oldClusters {
			for _, m := range oc.members {
				if gi, ok := groupOf[m.ident]; ok {
					eligible[gi] = append(eligible[gi], oc)
					break
				}
			}
		}
		chosen := make([]*highlightCluster, len(groups))
		for gi := range groups {
			if oc := ownedBy[gi]; oc != nil {
				chosen[gi] = oc
				reused[oc.id] = true
			}
		}
		for gi := range groups {
			if chosen[gi] != nil {
				continue
			}
			var pick *highlightCluster
			for _, oc := range eligible[gi] {
				if reused[oc.id] || superseded[oc.id] != 0 {
					continue
				}
				if pick == nil || oc.id < pick.id {
					pick = oc
				}
			}
			chosen[gi] = pick
			if pick != nil {
				reused[pick.id] = true
			}
		}
		for gi, oc := range chosen {
			if oc == nil {
				continue
			}
			for _, other := range eligible[gi] {
				if other.id != oc.id && !reused[other.id] && superseded[other.id] == 0 {
					superseded[other.id] = oc.id
				}
			}
		}
		for gi, g := range groups {
			old := chosen[gi]
			c := &highlightCluster{members: g.members, exported: old != nil && old.exported}
			if old != nil {
				c.id = old.id
				c.revision = old.revision
				c.frozenIdent = old.frozenIdent
			} else {
				hl.nextID++
				c.id = hl.nextID
				c.revision = 0
				hl.created++
			}
			c.selectRepresentative()
			c.signature = c.signatureOf()
			if old == nil {
				c.revision = 1
				newClusters = append(newClusters, c)
				ops = append(ops, pendingEmit{op: "create", snap: c.snapshot(c.revision, hl.include)})
				continue
			}
			if c.signature == old.signature {
				newClusters = append(newClusters, c)
				continue
			}
			c.revision++
			newClusters = append(newClusters, c)
			ops = append(ops, pendingEmit{op: "update", snap: c.snapshot(c.revision, hl.include)})
		}
		// Terminal records for old clusters of this continuity that are gone.
		for _, old := range oldClusters {
			if reused[old.id] {
				continue
			}
			revision := old.revision + 1
			if target, ok := superseded[old.id]; ok {
				ops = append(ops, pendingEmit{op: "superseded", snap: old.snapshot(revision, hl.include), supersededBy: target})
				continue
			}
			op := "expire"
			for _, m := range old.members {
				if causes != nil && causes[m.ident] == "revoke" {
					op = "revoke"
					break
				}
			}
			if op == "revoke" {
				hl.summary.RevokedCount++
			}
			ops = append(ops, pendingEmit{op: op, snap: old.snapshot(revision, hl.include)})
		}
	}
	// Bounded index: after expired candidates are gone, evict the earliest
	// peaks beyond the cluster cap.
	for len(newClusters) > highlightMaxClusters {
		evict := 0
		for i, c := range newClusters {
			if c.members[c.rep].peak < newClusters[evict].members[newClusters[evict].rep].peak {
				evict = i
			}
		}
		c := newClusters[evict]
		for _, m := range c.members {
			delete(hl.cands, m.ident)
			if causes != nil {
				causes[m.ident] = "expire"
			}
		}
		ops = append(ops, pendingEmit{op: "expire", snap: c.snapshot(c.revision+1, hl.include)})
		newClusters = append(newClusters[:evict], newClusters[evict+1:]...)
	}
	hl.clusters = newClusters
	// Distinct candidates folded into an existing cluster: every candidate
	// that did not create its own cluster. Different evidence for the same
	// playback is a single candidate, never a merge of two.
	hl.summary.MergedCount = max(0, hl.summary.CandidateCount-hl.created)
	return ops
}

// converge removes revoked and expired candidates, bounds de-duplication
// state and returns the records to emit outside the lock.
func (hl *highlightState) converge(H int64) []pendingEmit {
	hl.mu.Lock()
	defer hl.mu.Unlock()
	if hl.cands == nil {
		return nil
	}
	dirty := make(map[continuityKey]bool)
	causes := hl.pruneLocked(H, dirty)
	if len(dirty) == 0 {
		return nil
	}
	return hl.reclusterDirtyLocked(dirty, causes)
}

// exportPrecheck validates qualification, heard progress, PCM and picture
// coverage for a candidate before it is offered for export. The export
// implementation repeats every check on its own snapshot.
func (s *Session) exportPrecheck(c highlightSnapshot, H int64) (bool, string) {
	if c.exported {
		return false, "already-exported"
	}
	if c.coreEnd > H {
		return false, "awaiting-heard"
	}
	if H-c.peak > replayRetentionSamples {
		return false, "outside-export-window"
	}
	if c.coreEnd-c.coreStart > 45*media.LiveRate {
		return false, "core-too-long"
	}
	lo := max(int64(0), c.coreStart-media.LiveRate)
	hi := c.coreEnd
	if hi <= lo {
		return false, "empty-range"
	}
	if h := s.replay; h != nil {
		if !h.pcmReadable(lo, hi) {
			return false, "audio-not-retained"
		}
		if !s.replayCovers(lo, hi) {
			return false, "picture-not-retained"
		}
	}
	if s.audio != nil && !s.audioRangeAllowed(c.coreStart, c.coreEnd) {
		return false, "source-invalid"
	}
	return true, ""
}

// replayRetentionSamples mirrors the 60 s replay search window in samples.
const replayRetentionSamples = 60 * media.LiveRate

func abs64(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [24]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func ftoa(v float64) string {
	scaled := int64(v*1e6 + 0.5)
	if v < 0 {
		scaled = -int64(-v*1e6 + 0.5)
	}
	whole := scaled / 1e6
	frac := scaled % 1e6
	if frac < 0 {
		frac = -frac
	}
	digits := itoa64(frac)
	for len(digits) < 6 {
		digits = "0" + digits
	}
	return itoa64(whole) + "." + digits
}

// sortedTags keeps evidence tags stable in exposed data.
func sortedTags(tags []string) []string {
	out := append([]string(nil), tags...)
	sort.Strings(out)
	return out
}
