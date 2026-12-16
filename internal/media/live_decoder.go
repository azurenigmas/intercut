package media

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/audio"
)

var _ audio.Decoder = (*LiveDecoder)(nil)

type LiveDecoder struct {
	ctx       context.Context
	cancel    context.CancelFunc
	chunks    <-chan []float32
	readMu    sync.Mutex
	current   []float32
	delivered atomic.Int64
}

func NewLiveDecoder(ctx context.Context, chunks <-chan []float32) *LiveDecoder {
	ctx, cancel := context.WithCancel(ctx)
	return &LiveDecoder{ctx: ctx, cancel: cancel, chunks: chunks}
}

func (d *LiveDecoder) Len() int64       { return -1 }
func (d *LiveDecoder) Channels() int    { return LiveChannels }
func (d *LiveDecoder) SampleRate() int  { return LiveRate }
func (d *LiveDecoder) Delivered() int64 { return d.delivered.Load() }
func (d *LiveDecoder) Close() error {
	d.cancel()
	// Join any in-flight Read before the next player uses the same PCM channel.
	d.readMu.Lock()
	d.current = nil
	d.readMu.Unlock()
	return nil
}
func (d *LiveDecoder) SetPosition(frame int64) error {
	return errors.New("直播采用连续输出时钟")
}
func (d *LiveDecoder) Read(dst []float32) (int, error) {
	d.readMu.Lock()
	defer d.readMu.Unlock()
	if d.ctx.Err() != nil {
		return 0, io.EOF
	}
	if len(dst) < 2 {
		return 0, io.ErrShortBuffer
	}
	for len(d.current) == 0 {
		select {
		case <-d.ctx.Done():
			return 0, io.EOF
		case block, ok := <-d.chunks:
			if !ok {
				return 0, io.EOF
			}
			if len(block)%2 != 0 {
				return 0, io.ErrUnexpectedEOF
			}
			d.current = block
		}
	}
	n := copy(dst[:len(dst)&^1], d.current)
	d.current = d.current[n:]
	d.delivered.Add(int64(n / 2))
	return n, nil
}
