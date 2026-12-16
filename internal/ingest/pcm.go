package ingest

import (
	"sort"
	"sync"
)

// PCMBuffer keeps discontinuities visible to the scheduler. A read is
// available only when every requested sample exists in the same decoder run.
type PCMBuffer struct {
	mu       sync.RWMutex
	pieces   []PCM
	channels int
	frames   int64
}

func NewPCMBuffer(channels int, frames int64) *PCMBuffer {
	return &PCMBuffer{channels: channels, frames: frames}
}

func (b *PCMBuffer) Add(block PCM) {
	b.mu.Lock()
	defer b.mu.Unlock()
	end := block.Start + int64(len(block.Samples)/b.channels)
	if n := len(b.pieces); n > 0 {
		last := b.pieces[n-1]
		lastEnd := last.Start + int64(len(last.Samples)/b.channels)
		if block.Start < lastEnd {
			if end <= lastEnd {
				return
			}
			block.Samples = block.Samples[(lastEnd-block.Start)*int64(b.channels):]
			block.Start = lastEnd
		}
	}
	b.pieces = append(b.pieces, block)
	for len(b.pieces) > 1 {
		p := b.pieces[0]
		if p.Start+int64(len(p.Samples)/b.channels) > end-b.frames {
			break
		}
		b.pieces[0] = PCM{}
		b.pieces = b.pieces[1:]
	}
}

func (b *PCMBuffer) End() int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.pieces) == 0 {
		return 0
	}
	p := b.pieces[len(b.pieces)-1]
	return p.Start + int64(len(p.Samples)/b.channels)
}

func (b *PCMBuffer) Read(start int64, dst []float32) bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	ch := int64(b.channels)
	for _, p := range b.pieces[b.index(start):] {
		if p.Start > start {
			return false
		}
		from := (start - p.Start) * ch
		if from >= int64(len(p.Samples)) {
			continue
		}
		n := copy(dst, p.Samples[from:])
		dst = dst[n:]
		start += int64(n) / ch
		if len(dst) == 0 {
			return true
		}
	}
	return false
}

func (b *PCMBuffer) First() int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if len(b.pieces) == 0 {
		return 0
	}
	return b.pieces[0].Start
}

// Truncate discards pre-read audio after the last audible sample on a seek.
func (b *PCMBuffer) Truncate(at int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for n := len(b.pieces); n > 0; n-- {
		p := &b.pieces[n-1]
		if p.Start < at {
			p.Samples = p.Samples[:min(int64(len(p.Samples)), (at-p.Start)*int64(b.channels))]
			return
		}
		*p = PCM{}
		b.pieces = b.pieces[:n-1]
	}
}

// Caller holds b.mu. Piece ends increase strictly after overlap trimming.
func (b *PCMBuffer) index(at int64) int {
	return sort.Search(len(b.pieces), func(i int) bool {
		p := b.pieces[i]
		return p.Start+int64(len(p.Samples)/b.channels) > at
	})
}

// Resume returns the first possible block start after a permanent gap.
// A short undecoded tail must wait, not skip forward on every poll.
func (b *PCMBuffer) Resume(at, frames int64) int64 {
	b.mu.RLock()
	defer b.mu.RUnlock()
	end := at
	for _, p := range b.pieces[b.index(at):] {
		if p.Start > end {
			return p.Start
		}
		end = p.Start + int64(len(p.Samples)/b.channels)
		if end >= at+frames {
			break
		}
	}
	return at
}
