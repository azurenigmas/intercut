package ingest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

const (
	Clock        = 90000
	VideoPID     = 256
	AudioPID     = 257
	PMTPID       = 4096
	tsWrap       = 1 << 33
	DefaultBytes = 128 << 20
)

var ErrEvicted = errors.New("compressed buffer no longer covers the requested time")

type Range struct {
	Epoch           uint64
	Start, End      int64 // unwrapped 90 kHz presentation ticks
	Bytes           int
	Arrival         time.Time
	CapacityLimited bool
	Sealed          bool
}

type gop struct {
	keyEnd int // immutable prefix ending before the next video PES
	Range
	DTS     int64
	offset  int64
	packets []byte
	prefix  []byte
}

type Ring struct {
	mu       sync.Mutex
	notify   chan struct{}
	epoch    uint64
	ranges   []*gop
	next     int64
	size     int
	capacity int
	window   int64
	limited  bool
	sealed   bool
}

func NewRing(window time.Duration, capacity int) *Ring {
	return &Ring{notify: make(chan struct{}), capacity: capacity, window: int64(window) * Clock / int64(time.Second)}
}

func (r *Ring) signal() {
	close(r.notify)
	r.notify = make(chan struct{})
}

func (r *Ring) begin() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.epoch++
	r.limited = false
	r.sealed = false
	r.signal()
	return r.epoch
}

func (r *Ring) seal(epoch uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.epoch == epoch {
		r.sealed = true
		r.signal()
	}
}

func (r *Ring) append(epoch uint64, raw []byte, pts, dts int64, video, key bool, prefix []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != r.epoch {
		return
	}
	if video && len(r.ranges) > 0 {
		last := r.ranges[len(r.ranges)-1]
		if last.Epoch == epoch && last.keyEnd == 0 {
			last.keyEnd = len(last.packets)
		}
	}
	if key {
		r.ranges = append(r.ranges, &gop{
			Range: Range{Epoch: epoch, Start: pts, End: pts, Arrival: time.Now()},
			DTS:   dts, offset: r.next, prefix: append([]byte(nil), prefix...),
		})
	}
	if len(r.ranges) == 0 {
		return
	}
	last := r.ranges[len(r.ranges)-1]
	if last.Epoch != epoch {
		return
	}
	if len(last.packets)+len(raw) > r.capacity {
		r.size -= len(last.packets)
		r.ranges[len(r.ranges)-1] = nil
		r.ranges = r.ranges[:len(r.ranges)-1]
		r.signal()
		return
	}
	last.packets = append(last.packets, raw...)
	last.Bytes = len(last.packets)
	r.size += len(raw)
	r.next += int64(len(raw))
	if video {
		last.End = max(last.End, pts)
		last.Arrival = time.Now()
	}
	cutoff := last.Arrival.Add(-time.Duration(r.window) * time.Second / Clock)
	for len(r.ranges) > 1 {
		first := r.ranges[0]
		// Arrival time also ages out entries whose PTS origin was reset.
		if r.size <= r.capacity && first.Arrival.After(cutoff) && (first.Epoch != epoch || last.End-first.Start <= r.window) {
			break
		}
		if r.size > r.capacity && first.Epoch == epoch {
			r.limited = true
		}
		r.size -= len(first.packets)
		r.ranges[0] = nil
		r.ranges = r.ranges[1:]
	}
	// Wake the decoder as soon as video advances; audio before the next
	// video packet is normally delivered in the same burst.
	if video || key {
		r.signal()
	}
}

func (r *Ring) Bounds() (Range, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ranges) == 0 {
		return Range{}, false
	}
	tail := r.ranges[len(r.ranges)-1]
	if tail.Epoch != r.epoch {
		return Range{}, false
	}
	out := tail.Range
	for _, g := range r.ranges {
		if g.Epoch == out.Epoch {
			out.Start = g.Start
			break
		}
	}
	out.Bytes = r.size
	out.Sealed = r.sealed
	out.CapacityLimited = r.limited && out.End-out.Start < 90*Clock
	return out, true
}

func (r *Ring) Open(ctx context.Context, epoch uint64, at int64) (*Cursor, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	var best *gop
	for _, g := range r.ranges {
		if g.Epoch == epoch && g.Start <= at {
			best = g
		}
	}
	if best == nil {
		return nil, ErrEvicted
	}
	return &Cursor{ctx: ctx, ring: r, epoch: epoch, next: best.offset, prefix: append([]byte(nil), best.prefix...), Start: best.Start}, nil
}

// Snapshot pins the retained TS packets needed to decode [from, to] without
// waiting for more input. Existing packet bytes are immutable, so a snapshot
// remains usable after the live ring evicts its GOPs.
func (r *Ring) Snapshot(epoch uint64, from, to int64) (firstPTS int64, data io.Reader, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if from >= to {
		return 0, nil, ErrEvicted
	}
	var first = -1
	for i, g := range r.ranges {
		if g.Epoch == epoch && g.Start <= from {
			first = i
		}
	}
	if first < 0 {
		return 0, nil, ErrEvicted
	}
	head := r.ranges[first]
	parts := []io.Reader{bytes.NewReader(head.prefix)}
	next := head.offset
	covered := false
	for _, g := range r.ranges[first:] {
		if g.Epoch != epoch || g.offset != next || covered && g.Start >= to {
			break
		}
		parts = append(parts, bytes.NewReader(g.packets))
		next += int64(len(g.packets))
		covered = covered || g.End >= to || g.Start >= to
	}
	if !covered {
		return 0, nil, ErrEvicted
	}
	return head.Start, io.MultiReader(parts...), nil
}

// Wait waits for the first independently decodable picture in this epoch.
func (r *Ring) Wait(ctx context.Context, epoch uint64) (int64, error) {
	for {
		r.mu.Lock()
		for _, g := range r.ranges {
			if g.Epoch == epoch {
				r.mu.Unlock()
				return g.Start, nil
			}
		}
		n := r.notify
		ended := r.epoch != epoch || r.sealed
		r.mu.Unlock()
		if ended {
			return 0, io.EOF
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-n:
		}
	}
}

type Cursor struct {
	ctx    context.Context
	ring   *Ring
	epoch  uint64
	next   int64
	prefix []byte
	Start  int64
}

func (c *Cursor) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	for {
		if err := c.ctx.Err(); err != nil {
			return 0, err
		}
		r := c.ring
		r.mu.Lock()
		for _, g := range r.ranges {
			if g.Epoch != c.epoch {
				continue
			}
			if c.next < g.offset {
				r.mu.Unlock()
				return 0, ErrEvicted
			}
			if i := c.next - g.offset; i < int64(len(g.packets)) {
				n := copy(p, g.packets[i:])
				c.next += int64(n)
				r.mu.Unlock()
				return n, nil
			}
		}
		n := r.notify
		ended := r.epoch != c.epoch || r.sealed
		r.mu.Unlock()
		if ended {
			return 0, io.EOF
		}
		select {
		case <-c.ctx.Done():
			return 0, c.ctx.Err()
		case <-n:
		}
	}
}

func unwrap(value, near int64) int64 {
	value = near + (value-near)%tsWrap
	if value-near > tsWrap/2 {
		return value - tsWrap
	}
	if near-value > tsWrap/2 {
		return value + tsWrap
	}
	return value
}

// LatestKeyframe returns only a complete random access picture and the
// stream tables. Neither the ring lock nor a live cursor survives this call.
func (r *Ring) LatestKeyframe(epoch uint64, minPTS int64) (int64, io.Reader) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if epoch != r.epoch {
		return 0, nil
	}
	for i := len(r.ranges) - 1; i >= 0; i-- {
		g := r.ranges[i]
		if g.Epoch != epoch || g.Start < minPTS {
			break
		}
		if g.keyEnd > 0 {
			return g.Start, io.MultiReader(bytes.NewReader(g.prefix), bytes.NewReader(g.packets[:g.keyEnd]))
		}
	}
	return 0, nil
}
