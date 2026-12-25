package live

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
)

const (
	chatBucketMS = 2000
	chatBaseline = 10
	chatRetain   = 60
)

// ChatEvent contains only timing and an optional platform message ID. A local
// adapter sets SourceID to the configured caster ID and timestamps receipt.
type ChatEvent struct {
	SourceID   string    `json:"source_id"`
	ReceivedAt time.Time `json:"received_at,omitempty"`
	ID         string    `json:"id,omitempty"`
}

type ChatHighlight struct {
	TimelineMS int64    `json:"timeline_ms"`
	Rooms      []string `json:"rooms"`
	Messages   int      `json:"messages"`
}

type chatQualKey struct {
	qual    *qualification
	version uint64
}

type chatRadar struct {
	mu      sync.Mutex
	latest  int64
	buckets map[int64]map[string]int
	seen    map[[2]string]int64
	// Scoring statistics are isolated per qualification token AND per
	// tracking version. A relock that increments the tracker version keeps
	// the same admission token, so qualification alone is not enough.
	qualified map[int64]map[chatQualKey]int
	revision  uint64
	// Latest observed tracking version per qualification, used to purge old
	// counts as soon as a version bump is observed.
	lastVersion map[*qualification]uint64

	cache        []chatScorePeak
	cacheRev     uint64
	cacheAt      int64
	cacheVer     uint64
	cacheInit    bool
	versionEpoch uint64
	// Active source tracking versions at query time. The direct radar tests
	// and legacy helper keep versionFilter false.
	versionFilter  bool
	activeVersions map[*qualification]uint64
}

// chatScorePeak is one closed cross-room burst with the qualifications that
// produced it, kept internally for later invalidation.
type chatScorePeak struct {
	timelineMS int64
	messages   int
	rooms      []chatRoomQual
}

type chatRoomQual struct {
	qual    *qualification
	version uint64
	caster  string
	label   string
	roomKey string
	count   int
}

// scorePeaks returns closed chat bursts for the current clock. Revoked
// qualifications and stale tracking versions are filtered at read time and
// the snapshot is cached by bucket and input revision.
func (s *Session) scorePeaks() []chatScorePeak {
	active, filter := s.chatActiveVersions()
	peaks, _ := s.chat.scorePeaksVersioned(s.elapsed(1000)/chatBucketMS, active, filter)
	return peaks
}

// chatActiveVersions snapshots the current tracking version of every live
// qualified source. Qualification tokens alone survive relock version bumps,
// so chat peaks must be checked against this map.
func (s *Session) chatActiveVersions() (map[*qualification]uint64, bool) {
	s.mu.RLock()
	if s.sources == nil {
		s.mu.RUnlock()
		return nil, false
	}
	list := make([]*source, 0, len(s.sources))
	for _, src := range s.sources {
		list = append(list, src)
	}
	s.mu.RUnlock()
	versions := make(map[*qualification]uint64, len(list))
	for _, src := range list {
		if src == nil || src.retired.Load() {
			continue
		}
		t := src.track.Load()
		if !src.accepts(t) || !t.status.EligibleForDirector() || src.superseded.Load() || s.warming.Load() == src {
			continue
		}
		q := t.qualification()
		if q == nil || !q.valid() {
			continue
		}
		versions[q] = t.version
	}
	return versions, true
}

// chatCurvePeaks filters score peaks to the plan window. A peak contributes
// only while every participating qualification is still alive, and adjacent
// peaks were already collapsed once by the radar.
func (s *Session) chatCurvePeaks(startMS, endMS int64) []director.ChatPeak {
	peaks := s.scorePeaks()
	var out []director.ChatPeak
	for i := range peaks {
		pk := &peaks[i]
		if pk.timelineMS+director.ChatPeakHalfWindowMs <= startMS || pk.timelineMS-director.ChatPeakHalfWindowMs >= endMS {
			continue
		}
		alive := true
		for _, room := range pk.rooms {
			if !room.qual.valid() {
				alive = false
				break
			}
		}
		if !alive || len(pk.rooms) < 2 {
			continue
		}
		out = append(out, director.ChatPeak{TimelineMS: pk.timelineMS, RoomCount: len(pk.rooms), Messages: pk.messages})
	}
	return out
}

func (s *Session) chatRevision() uint64 {
	active, filter := s.chatActiveVersions()
	s.chat.mu.Lock()
	defer s.chat.mu.Unlock()
	s.chat.updateVersionsLocked(active, filter)
	return s.chat.revision
}

// AddChat maps a local receipt time to the aligned programme source clock.
// Events received before the input has a reliable clock are ignored.
func (s *Session) AddChat(e ChatEvent) bool {
	now := time.Now()
	if e.ReceivedAt.IsZero() {
		e.ReceivedAt = now
	}
	if e.SourceID == "" || len(e.ID) > 256 || e.ReceivedAt.Before(now.Add(-10*time.Second)) || e.ReceivedAt.After(now.Add(time.Second)) {
		return false
	}
	s.mu.RLock()
	src := s.sources[e.SourceID]
	s.mu.RUnlock()
	if src == nil || src.retired.Load() || s.warming.Load() == src || src.superseded.Load() {
		return false
	}
	t := src.track.Load()
	if !src.accepts(t) || !t.status.EligibleForDirector() {
		return false
	}
	b, ok := src.ring.Bounds()
	delta := e.ReceivedAt.Sub(b.Arrival)
	if !ok || b.Epoch != t.lane.epoch || delta < -10*time.Second || delta > 2*time.Second {
		return false
	}
	native := b.End*analysisRate/ingest.Clock + int64(delta)*analysisRate/int64(time.Second)
	point := t.timeline(native) * 1000 / analysisRate
	if !s.chat.add(e.SourceID, e.ID, point) {
		return false
	}
	// Legacy ChatHighlights keeps accepting id-less events, but scoring needs
	// a non-empty message ID to prove uniqueness. Empty IDs never reach the
	// qualified score statistics.
	if e.ID != "" {
		s.chat.addQualifiedMessage(t.qualification(), t.version, e.ID, point)
	}
	return true
}

// ReadChat accepts a JSON Lines stream from a local, authorized chat adapter.
// The caller owns the input and may close it to end the read.
func (s *Session) ReadChat(input io.Reader) error {
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 1024), 16*1024)
	for line := 1; scanner.Scan(); line++ {
		var e ChatEvent
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return fmt.Errorf("chat event line %d: %w", line, err)
		}
		s.AddChat(e)
	}
	return scanner.Err()
}

func (s *Session) ChatHighlights() []ChatHighlight {
	if s.ctx.Err() != nil {
		return nil
	}
	return s.chat.highlights(s.elapsed(1000) / chatBucketMS)
}

func (r *chatRadar) add(room, id string, timelineMS int64) bool {
	if timelineMS < 0 {
		return false
	}
	index := timelineMS / chatBucketMS
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.buckets == nil {
		r.buckets = make(map[int64]map[string]int)
		r.seen = make(map[[2]string]int64)
	}
	if index > r.latest {
		r.expire(index)
	}
	if index <= r.latest-chatRetain {
		return false
	}
	if r.buckets[index] == nil {
		r.buckets[index] = make(map[string]int)
	}
	if r.buckets[index][room] >= 256 {
		return false
	}
	if id != "" {
		key := [2]string{room, id}
		if _, exists := r.seen[key]; exists {
			return false
		}
		r.seen[key] = index
	}
	r.buckets[index][room]++
	r.revision++
	return true
}

func (r *chatRadar) expire(index int64) {
	r.latest = index
	for i := range r.buckets {
		if i <= index-chatRetain {
			delete(r.buckets, i)
		}
	}
	for i := range r.qualified {
		if i <= index-chatRetain {
			delete(r.qualified, i)
		}
	}
	for id, i := range r.seen {
		if i <= index-chatRetain {
			delete(r.seen, id)
		}
	}
	for q := range r.lastVersion {
		if q == nil || !q.valid() {
			delete(r.lastVersion, q)
		}
	}
}

// addQualified records one message for the scoring statistics under the
// source qualification that delivered it. Messages without a live
// qualification can never contribute to a scoring peak. This legacy helper
// leaves version isolation to scorePeaksVersioned and stays compatible with
// direct radar tests.
func (r *chatRadar) addQualified(q *qualification, timelineMS int64) bool {
	return r.addQualifiedKey(chatQualKey{qual: q}, timelineMS)
}

// addQualifiedMessage records one scored chat message. Empty IDs are refused:
// the adapter contract only deduplicates non-empty platform message IDs.
func (r *chatRadar) addQualifiedMessage(q *qualification, version uint64, id string, timelineMS int64) bool {
	if id == "" || len(id) > 256 {
		return false
	}
	return r.addQualifiedKey(chatQualKey{qual: q, version: version}, timelineMS)
}

func (r *chatRadar) addQualifiedKey(key chatQualKey, timelineMS int64) bool {
	q := key.qual
	if q == nil || !q.valid() || timelineMS < 0 {
		return false
	}
	index := timelineMS / chatBucketMS
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.qualified == nil {
		r.qualified = make(map[int64]map[chatQualKey]int)
		r.lastVersion = make(map[*qualification]uint64)
	}
	if index > r.latest {
		r.expire(index)
	}
	if index <= r.latest-chatRetain {
		return false
	}
	if prev, ok := r.lastVersion[q]; ok && prev != key.version {
		r.purgeQualificationLocked(q, key.version)
	}
	r.lastVersion[q] = key.version
	bucket := r.qualified[index]
	if bucket == nil {
		bucket = make(map[chatQualKey]int)
		r.qualified[index] = bucket
	}
	if bucket[key] >= 256 {
		return false
	}
	bucket[key]++
	r.revision++
	return true
}

// purgeQualificationLocked drops counts belonging to an older tracking
// version of one qualification so old and new versions can never combine.
func (r *chatRadar) purgeQualificationLocked(q *qualification, keep uint64) {
	for i, bucket := range r.qualified {
		for key := range bucket {
			if key.qual == q && key.version != keep {
				delete(bucket, key)
				r.revision++
			}
		}
		if len(bucket) == 0 {
			delete(r.qualified, i)
		}
	}
}

// allowedKeyLocked applies qualification liveness and, when a Session queried
// the radar, the current tracking version of each active source.
func (r *chatRadar) allowedKeyLocked(key chatQualKey) bool {
	if key.qual == nil || !key.qual.valid() {
		return false
	}
	if !r.versionFilter {
		return true
	}
	v, ok := r.activeVersions[key.qual]
	return ok && v == key.version
}

func (r *chatRadar) updateVersionsLocked(active map[*qualification]uint64, filter bool) {
	same := r.versionFilter == filter && len(r.activeVersions) == len(active)
	if same {
		for q, v := range active {
			if current, ok := r.activeVersions[q]; !ok || current != v {
				same = false
				break
			}
		}
	}
	if same {
		return
	}
	r.versionFilter = filter
	r.activeVersions = make(map[*qualification]uint64, len(active))
	for q, v := range active {
		r.activeVersions[q] = v
	}
	r.versionEpoch++
	purged := false
	for i, bucket := range r.qualified {
		for key := range bucket {
			if !r.allowedKeyLocked(key) {
				delete(bucket, key)
				purged = true
			}
		}
		if len(bucket) == 0 {
			delete(r.qualified, i)
		}
	}
	if purged {
		r.revision++
	}
}

// scorePeaks returns the closed cross-room bursts used for scoring and
// evidence. Cached per input revision, tracking version epoch and closed
// bucket; revoked qualifications and stale tracking versions are dropped
// immediately.
func (r *chatRadar) scorePeaks(clock int64) ([]chatScorePeak, uint64) {
	return r.scorePeaksVersioned(clock, nil, false)
}

func (r *chatRadar) scorePeaksVersioned(clock int64, active map[*qualification]uint64, filter bool) ([]chatScorePeak, uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.updateVersionsLocked(active, filter)
	if clock > r.latest {
		r.expire(clock)
	}
	if !(r.cacheInit && r.cacheAt == clock && r.cacheRev == r.revision && r.cacheVer == r.versionEpoch) {
		r.rebuildPeaks(clock)
	}
	// Revoked/stale tracking versions are filtered on every read: the cache
	// stores the raw burst computation, never a liveness decision.
	var out []chatScorePeak
	for _, pk := range r.cache {
		var rooms []chatRoomQual
		messages := 0
		for _, room := range pk.rooms {
			if !r.allowedKeyLocked(chatQualKey{qual: room.qual, version: room.version}) {
				continue
			}
			rooms = append(rooms, room)
			messages += room.count
		}
		if len(rooms) < 2 {
			continue
		}
		out = append(out, chatScorePeak{timelineMS: pk.timelineMS, messages: messages, rooms: rooms})
	}
	return out, r.revision
}

func (r *chatRadar) rebuildPeaks(clock int64) {
	var peaks []chatScorePeak
	for i := max(int64(chatBaseline+1), r.latest-chatRetain+1); i < clock; i++ {
		perQual := make(map[chatQualKey]int)
		for n := i - 1; n <= i; n++ {
			for key, count := range r.qualified[n] {
				if !r.allowedKeyLocked(key) {
					continue
				}
				perQual[key] += count
			}
		}
		// Collapse duplicate rooms and drop revoked/stale qualifications. Each
		// retained room carries its own tracking version so baseline and burst
		// never mix versions.
		byRoom := make(map[string]chatRoomQual)
		for key, count := range perQual {
			q := key.qual
			if !r.allowedKeyLocked(key) {
				continue
			}
			if prev, ok := byRoom[q.roomKey]; ok {
				if prev.qual != q && count > prev.count {
					byRoom[q.roomKey] = chatRoomQual{qual: q, version: key.version, caster: q.caster, label: q.label, roomKey: q.roomKey, count: count}
				}
				continue
			}
			byRoom[q.roomKey] = chatRoomQual{qual: q, version: key.version, caster: q.caster, label: q.label, roomKey: q.roomKey, count: count}
		}
		var peak chatScorePeak
		peak.timelineMS = i * chatBucketMS
		for _, room := range byRoom {
			var prior int
			for n := i - 2; n > i-2-chatBaseline; n-- {
				if bucket := r.qualified[n]; bucket != nil {
					prior += bucket[chatQualKey{qual: room.qual, version: room.version}]
				}
			}
			if room.count >= max(3, (4*prior+chatBaseline-1)/chatBaseline+2) {
				peak.rooms = append(peak.rooms, room)
				peak.messages += room.count
			}
		}
		if len(peak.rooms) < 2 {
			continue
		}
		sort.Slice(peak.rooms, func(a, b int) bool { return peak.rooms[a].roomKey < peak.rooms[b].roomKey })
		if n := len(peaks); n > 0 && peak.timelineMS-peaks[n-1].timelineMS <= chatBucketMS {
			if len(peak.rooms) > len(peaks[n-1].rooms) || len(peak.rooms) == len(peaks[n-1].rooms) && peak.messages > peaks[n-1].messages {
				peaks[n-1] = peak
			}
		} else {
			peaks = append(peaks, peak)
		}
	}
	r.cache, r.cacheRev, r.cacheAt, r.cacheVer, r.cacheInit = peaks, r.revision, clock, r.versionEpoch, true
}

func (r *chatRadar) highlights(clock int64) []ChatHighlight {
	r.mu.Lock()
	defer r.mu.Unlock()
	if clock > r.latest {
		r.expire(clock)
	}
	var peaks []ChatHighlight
	// Use two adjacent buckets so a burst across a boundary can still
	// resonate. Each room must exceed its own recent traffic baseline.
	for i := max(int64(chatBaseline+1), r.latest-chatRetain+1); i < clock; i++ {
		totals := make(map[string]int)
		for n := i - 1; n <= i; n++ {
			for room, count := range r.buckets[n] {
				totals[room] += count
			}
		}
		peak := ChatHighlight{TimelineMS: i * chatBucketMS}
		for room, count := range totals {
			var prior int
			for n := i - 2; n > i-2-chatBaseline; n-- {
				prior += r.buckets[n][room]
			}
			if count >= max(3, (4*prior+chatBaseline-1)/chatBaseline+2) {
				peak.Rooms = append(peak.Rooms, room)
				peak.Messages += count
			}
		}
		if len(peak.Rooms) < 2 {
			continue
		}
		sort.Strings(peak.Rooms)
		if n := len(peaks); n > 0 && peak.TimelineMS-peaks[n-1].TimelineMS <= chatBucketMS {
			if len(peak.Rooms) > len(peaks[n-1].Rooms) || len(peak.Rooms) == len(peaks[n-1].Rooms) && peak.Messages > peaks[n-1].Messages {
				peaks[n-1] = peak
			}
		} else {
			peaks = append(peaks, peak)
		}
	}
	return peaks
}
