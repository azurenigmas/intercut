// android-probe processes only the parent app's luma frames over private pipes.
package main

import (
	"encoding/binary"
	"io"
	"math"
	"os"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/content"
)

type probe struct {
	detector content.Detector
	previous content.Signature
	last     time.Duration
	seen     bool
	lastSec  int
	lastClk  time.Duration
	hasClk   bool
}

func (p *probe) sample(at time.Duration, frame []byte) content.Kind {
	if p.seen && (at < p.last || at-p.last >= content.Expiry) {
		*p = probe{}
	}
	if p.seen && at-p.last < time.Second {
		return p.detector.Kind
	}
	sig := content.Fingerprint(frame)
	e := content.Inspect(frame)
	if p.detector.Kind != content.Match {
		switch e.Feature {
		case "replay", "review", "statistics":
			e.Score = 0
		}
	}
	if p.seen && !sig.Moving(&p.previous) {
		e.Score = 0
	}
	p.seen, p.previous, p.last = true, sig, at
	return p.detector.Observe(at, e)
}

func run(r io.Reader, w io.Writer) error {
	var p probe
	var header [16]byte
	frame := make([]byte, content.Width*content.Height)
	var epoch uint64
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		if _, err := io.ReadFull(r, frame); err != nil {
			return err
		}
		if id := binary.BigEndian.Uint64(header[:]); id != epoch {
			p = probe{}
			epoch = id
		}
		pts := time.Duration(binary.BigEndian.Uint64(header[8:])) * time.Microsecond
		var result byte
		switch p.sample(pts, frame) {
		case content.Match:
			result = 1
		case content.NonMatch:
			result = 2
		}
		if _, err := w.Write([]byte{result}); err != nil {
			return err
		}
	}
}

type clockRead struct {
	sec   int32
	conf  uint16
	flags byte // 0=none, 1=coarse, 2=edge-flip
}

func (p *probe) sampleClock(at time.Duration, frame []byte) (content.Kind, clockRead) {
	if p.seen && (at < p.last || at-p.last >= content.Expiry) {
		*p = probe{}
	}
	kind := p.sample(at, frame)
	var out clockRead
	if kind == content.Match {
		if sec, conf, ok := align.ReadLiveKPLClock(frame, content.Width, content.Height, content.Width, true); ok && conf >= 0.72 {
			out.sec = int32(sec)
			out.conf = uint16(math.Round(min(1, max(0, conf)) * 10000))
			out.flags = 1
			if p.hasClk && sec == p.lastSec+1 && at > p.lastClk && at-p.lastClk <= 150*time.Millisecond {
				out.flags = 2
			}
			p.lastSec, p.lastClk, p.hasClk = sec, at, true
		}
	}
	return kind, out
}

func runFrame(r io.Reader, w io.Writer) error {
	var p probe
	var header [16]byte
	var out [8]byte
	frame := make([]byte, content.Width*content.Height)
	var epoch uint64
	for {
		if _, err := io.ReadFull(r, header[:]); err != nil {
			return err
		}
		if _, err := io.ReadFull(r, frame); err != nil {
			return err
		}
		if id := binary.BigEndian.Uint64(header[:]); id != epoch {
			p = probe{}
			epoch = id
		}
		pts := time.Duration(binary.BigEndian.Uint64(header[8:])) * time.Microsecond
		kind, clk := p.sampleClock(pts, frame)
		out[0] = 0
		switch kind {
		case content.Match:
			out[0] = 1
		case content.NonMatch:
			out[0] = 2
		}
		out[1] = clk.flags
		binary.BigEndian.PutUint16(out[2:4], clk.conf)
		binary.BigEndian.PutUint32(out[4:8], uint32(clk.sec))
		if _, err := w.Write(out[:]); err != nil {
			return err
		}
	}
}

func main() {
	entry := run
	if len(os.Args) == 2 {
		switch os.Args[1] {
		case "audio":
			entry = runAudio
		case "frame":
			entry = runFrame
		}
	}
	if err := entry(os.Stdin, os.Stdout); err != io.EOF {
		os.Exit(1)
	}
}
