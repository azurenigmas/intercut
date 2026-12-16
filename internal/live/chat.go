package live

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"sync"
	"time"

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

type chatRadar struct {
	mu      sync.Mutex
	latest  int64
	buckets map[int64]map[string]int
	seen    map[[2]string]int64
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
	if src == nil || src.retired.Load() {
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
	return s.chat.add(e.SourceID, e.ID, point)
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
	return true
}

func (r *chatRadar) expire(index int64) {
	r.latest = index
	for i := range r.buckets {
		if i <= index-chatRetain {
			delete(r.buckets, i)
		}
	}
	for id, i := range r.seen {
		if i <= index-chatRetain {
			delete(r.seen, id)
		}
	}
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
