package ingest

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/asticode/go-astits"
	"github.com/azurenigmas/intercut/internal/platform"
)

type Format struct {
	Width, Height int
	FPS           float64
}

var dimensions = regexp.MustCompile("[ ,]([0-9]{2,5})x([0-9]{2,5})[ ,]")
var frameRate = regexp.MustCompile("([0-9.]+) fps")

type formatReader struct {
	publish func(Format)
	tail    string
}

// Consume FFmpeg diagnostics without retaining signed URLs or printing headers.
func (r *formatReader) Write(p []byte) (int, error) {
	if r.publish == nil {
		return len(p), nil
	}
	lines := strings.Split(r.tail+string(p), "\n")
	r.tail = lines[len(lines)-1]
	if len(r.tail) > 8192 {
		r.tail = ""
	}
	for _, line := range lines[:len(lines)-1] {
		if !strings.Contains(line, "Video:") {
			continue
		}
		m := dimensions.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		var f Format
		f.Width, _ = strconv.Atoi(m[1])
		f.Height, _ = strconv.Atoi(m[2])
		if a := frameRate.FindStringSubmatch(line); a != nil {
			f.FPS, _ = strconv.ParseFloat(a[1], 64)
		}
		r.publish(f)
		r.publish = nil
		r.tail = ""
		break
	}
	return len(p), nil
}

type Capture struct {
	Format func(Format)
	FFmpeg string
	Ring   *Ring
}

func (c Capture) Run(ctx context.Context, stream platform.Stream, open func(context.Context, uint64)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	args := []string{"-hide_banner", "-nostdin", "-loglevel", "info", "-nostats", "-copyts", "-fflags", "+genpts+discardcorrupt", "-probesize", "768000", "-analyzeduration", "1000000"}
	if stream.File {
		args = append(args, "-readrate", "1")
	}
	args = append(args, stream.FFmpegInput()...)
	args = append(args, "-map", "0:V:0", "-map", "0:a:0", "-c", "copy", "-streamid", "0:256", "-streamid", "1:257",
		"-mpegts_copyts", "1", "-muxdelay", "0", "-muxpreload", "0", "-flush_packets", "1", "-f", "mpegts", "pipe:1")
	cmd := exec.CommandContext(ctx, c.FFmpeg, args...)
	platform.HideWindow(cmd)
	cmd.Stderr = &formatReader{publish: c.Format}
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	err = c.IndexTS(ctx, out, stream.File, open)
	if err != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil && err == nil {
		return ctx.Err()
	}
	if err != nil || waitErr != nil {
		return errors.New("FFmpeg 压缩流读取失败")
	}
	return io.EOF
}

// IndexTS consumes a single muxer run. Join the old lane before publishing
// its successor, including on parser errors and cancellation.
func (c Capture) IndexTS(ctx context.Context, input io.Reader, file bool, open func(context.Context, uint64)) error {
	epoch, stopEpoch, epochDone := c.beginEpoch(ctx, open)
	defer func() { stopEpoch(); <-epochDone }()
	// FFmpeg emits 188-byte packets. Tee each read so the indexed TS is
	// byte-for-byte what the muxer wrote, including audio and PSI packets.
	reader := &packetBytes{Reader: bufio.NewReaderSize(input, 64<<10)}
	dmx := astits.NewDemuxer(ctx, reader, astits.DemuxerOptPacketSize(astits.MpegTsPacketSize))
	var pat, pmt [astits.MpegTsPacketSize]byte
	var lastDTS int64
	haveDTS := false
	for {
		reader.n = 0
		p, err := dmx.NextPacket()
		if err != nil {
			if !errors.Is(err, astits.ErrNoMorePackets) {
				return err
			}
			break
		}
		pid := p.Header.PID
		if pid == 0 {
			copy(pat[:], reader.raw[:])
		}
		if pid == PMTPID {
			copy(pmt[:], reader.raw[:])
		}
		video := pid == VideoPID && p.Header.PayloadUnitStartIndicator
		var pts, dts int64
		if video {
			var valid bool
			pts, dts, valid = pesTimes(p.Payload)
			video = valid
		}
		if video {
			if haveDTS {
				dts = unwrap(dts, lastDTS)
				pts = unwrap(pts, dts)
				if dts < lastDTS-Clock/2 || dts > lastDTS+2*Clock {
					stopEpoch()
					<-epochDone
					epoch, stopEpoch, epochDone = c.beginEpoch(ctx, open)
				}
			} else {
				// A small negative DTS at the start of a file wraps to the
				// end of the 33-bit timebase. Keep the start near its PTS.
				dts = unwrap(dts, pts)
			}
			lastDTS, haveDTS = dts, true
		}
		key := video && p.AdaptationField != nil && p.AdaptationField.RandomAccessIndicator && pat[0] == 0x47 && pmt[0] == 0x47
		var prefix []byte
		if key {
			prefix = append(append(make([]byte, 0, 376), pat[:]...), pmt[:]...)
		}
		c.Ring.append(epoch, reader.raw[:], pts, dts, video, key, prefix)
	}
	if file && ctx.Err() == nil {
		c.Ring.seal(epoch)
		<-epochDone
	} else {
		c.Ring.begin()
	}
	return ctx.Err()
}

type packetBytes struct {
	io.Reader
	raw [astits.MpegTsPacketSize]byte
	n   int
}

func (r *packetBytes) Read(dst []byte) (int, error) {
	n, err := r.Reader.Read(dst)
	r.n += copy(r.raw[r.n:], dst[:n])
	return n, err
}

func pesTimes(p []byte) (pts, dts int64, ok bool) {
	if len(p) < 14 || p[0] != 0 || p[1] != 0 || p[2] != 1 || p[7]&0x80 == 0 {
		return 0, 0, false
	}
	pts = pesTimestamp(p[9:14])
	dts = pts
	if p[7]&0x40 != 0 && len(p) >= 19 {
		dts = pesTimestamp(p[14:19])
	}
	return pts, dts, true
}

func pesTimestamp(b []byte) int64 {
	return int64(b[0]&14)<<29 | int64(b[1])<<22 | int64(b[2]&254)<<14 | int64(b[3])<<7 | int64(b[4])>>1
}

func (c Capture) beginEpoch(parent context.Context, open func(context.Context, uint64)) (uint64, context.CancelFunc, <-chan struct{}) {
	epoch := c.Ring.begin()
	ctx, stop := context.WithCancel(parent)
	done := make(chan struct{})
	go func() { defer close(done); open(ctx, epoch) }()
	return epoch, stop, done
}
