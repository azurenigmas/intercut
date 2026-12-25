package live

import (
	"sort"
	"sync"
	"sync/atomic"

	"github.com/azurenigmas/intercut/internal/content"
)

// contextBoundary marks an aligned session-timeline position where a known
// content phase started (BP, replay, review, settlement), where live
// coverage resumed after such a phase, or where a source lost its
// qualification. Positions come from the observed source PTS, so a delayed
// programme and late ASR results are both split at the real boundary instead
// of at the moment a sentence happened to be certified.
type contextBoundary struct {
	atMS    int64
	feature string
}

// highlightRuntime keeps per-session boundary history and incremental
// evaluation counters. It is embedded in Session and only touched through
// its own mutex.
type highlightRuntime struct {
	mu               sync.Mutex
	boundaries       []contextBoundary
	current          string
	seq              uint64
	heardSeq         uint64
	evidenceComputes atomic.Uint64
}

func (s *Session) runtime() *highlightRuntime { return &s.rt }

// boundaryFeature reports whether a classifier feature names a known phase
// boundary. These scenes separate game contexts for reversal pairing.
func boundaryFeature(name string) bool {
	switch name {
	case "draft", "replay", "review", "statistics":
		return true
	}
	return false
}

// contextBoundaryRetention bounds how much boundary history is kept.
const contextBoundaryRetentionMS = 600_000
const contextBoundaryMax = 64

// noteContentBoundary records a content phase observation at its aligned
// session-timeline position. Entering a boundary feature places one boundary;
// weak, unclassified or low-confidence frames never move it.
func (s *Session) noteContentBoundary(e content.Evidence, atMS int64) {
	rt := s.runtime()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if boundaryFeature(e.Feature) {
		if e.Score <= 0 {
			return
		}
		if rt.current != e.Feature {
			rt.current = e.Feature
			rt.addBoundaryLocked(atMS, e.Feature)
			s.contextEpoch.Add(1)
		}
		return
	}
	if e.Score < content.Hold {
		return
	}
	// A confident live scene resumes the context after a boundary. The
	// resume position is itself a boundary so content inside the interrupted
	// phase (replay, BP, review) never pairs with the resumed live phase.
	if rt.current != "" {
		rt.current = ""
		rt.addBoundaryLocked(atMS, "live")
		s.contextEpoch.Add(1)
	}
}

// addContextBoundaryAt records a boundary at an explicit aligned position.
func (s *Session) addContextBoundaryAt(atMS int64, feature string) {
	rt := s.runtime()
	rt.mu.Lock()
	rt.addBoundaryLocked(atMS, feature)
	rt.mu.Unlock()
	s.contextEpoch.Add(1)
}

func (rt *highlightRuntime) addBoundaryLocked(atMS int64, feature string) {
	if atMS < 0 {
		atMS = 0
	}
	rt.seq++
	rt.boundaries = append(rt.boundaries, contextBoundary{atMS: atMS, feature: feature})
	sort.SliceStable(rt.boundaries, func(i, j int) bool { return rt.boundaries[i].atMS < rt.boundaries[j].atMS })
	latest := rt.boundaries[len(rt.boundaries)-1].atMS
	keep := rt.boundaries[:0]
	for _, b := range rt.boundaries {
		if b.atMS >= latest-contextBoundaryRetentionMS {
			keep = append(keep, b)
		}
	}
	clear(rt.boundaries[len(keep):])
	rt.boundaries = keep
	if len(rt.boundaries) > contextBoundaryMax {
		rt.boundaries = append([]contextBoundary(nil), rt.boundaries[len(rt.boundaries)-contextBoundaryMax:]...)
	}
}

// contextBoundaryBetween reports whether any observed content boundary lies
// strictly after fromMS and at or before toMS on the aligned timeline.
func (s *Session) contextBoundaryBetween(fromMS, toMS int64) bool {
	if toMS <= fromMS {
		return false
	}
	rt := s.runtime()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for _, b := range rt.boundaries {
		if b.atMS > fromMS && b.atMS <= toMS {
			return true
		}
	}
	return false
}

func (s *Session) contextSeq() uint64 {
	rt := s.runtime()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.seq
}

// noteHeard advances the certification sequence so cached evaluations know a
// new potential reversal assertion exists.
func (s *Session) noteHeard() {
	rt := s.runtime()
	rt.mu.Lock()
	rt.heardSeq++
	rt.mu.Unlock()
}

func (s *Session) heardSeq() uint64 {
	rt := s.runtime()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.heardSeq
}
