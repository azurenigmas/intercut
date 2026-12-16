// Render one audited programme from local, time-aligned 48 kHz stereo
// float files. This offline tool has no player and no audio device.
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"os"
	"path/filepath"

	"github.com/azurenigmas/intercut/internal/media"
)

type shot struct {
	Source string
	At     int64
}

type job struct {
	Dir, Output string
	Start, End  int64
	Delay       int
	Shots       []shot
}

func main() {
	if err := run(os.Stdin); err != nil {
		log.Fatal(err)
	}
}
func run(input io.Reader) error {
	var j job
	if err := json.NewDecoder(input).Decode(&j); err != nil {
		return err
	}
	if j.Start < 0 || j.End <= j.Start || len(j.Shots) == 0 || j.Shots[0].At != j.Start {
		return fmt.Errorf("invalid timeline")
	}
	out, err := os.Create(j.Output)
	if err != nil {
		return err
	}
	defer out.Close()
	w := bufio.NewWriterSize(out, 256*1024)
	target := (j.End - j.Start) * 2
	var written int64
	var failure error
	emit := func(pcm []float32) {
		if failure != nil || written >= target {
			return
		}
		v := pcm[:min(int64(len(pcm)), target-written)]
		failure = binary.Write(w, binary.LittleEndian, v)
		written += int64(len(v))
	}
	master := media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(j.Delay))
	const half = media.LiveFade / 2
	var old [media.LiveFade * 2]float32
	for i, s := range j.Shots {
		start, stop := s.At, j.End
		if i > 0 {
			start -= half
		}
		if i+1 < len(j.Shots) {
			stop = j.Shots[i+1].At + half
		}
		if stop-start < 2*media.LiveFade || start < j.Start || stop > j.End {
			return fmt.Errorf("short shot %v", s)
		}
		if !filepath.IsLocal(s.Source) {
			return fmt.Errorf("invalid source")
		}
		f, err := os.Open(filepath.Join(j.Dir, s.Source+".stereo"))
		if err != nil {
			return err
		}
		stream := io.NewSectionReader(f, start*8, (stop-start)*8)
		read := func(dst []float32) error {
			if err := binary.Read(stream, binary.LittleEndian, dst); err != nil {
				return err
			}
			for _, v := range dst {
				if math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
					return fmt.Errorf("invalid PCM")
				}
			}
			return nil
		}
		err = func() error {
			defer f.Close()
			if i > 0 {
				var next, mix [media.LiveFade * 2]float32
				if err := read(next[:]); err != nil {
					return err
				}
				media.BlendLive(mix[:], old[:], next[:], 0, media.LiveCorrelation(old[:], next[:]))
				master.Push(mix[:], emit)
				start += media.LiveFade
			}
			if i+1 < len(j.Shots) {
				stop -= media.LiveFade
			}
			var chunk [9600]float32
			for start < stop {
				frames := min(stop-start, int64(len(chunk)/2))
				part := chunk[:2*frames]
				if err := read(part); err != nil {
					return err
				}
				master.Push(part, emit)
				start += frames
			}
			if i+1 < len(j.Shots) {
				return read(old[:])
			}
			return nil
		}()
		if err != nil {
			return fmt.Errorf("source %s: %w", s.Source, err)
		}
	}
	// Drain the finite lookahead and the oversampled limiter, never write
	// padding or reset filters at a shot boundary.
	var silence [9600]float32
	for i := 0; written < target && i < 100 && failure == nil; i++ {
		master.Push(silence[:], emit)
	}
	if failure != nil {
		return failure
	}
	if written != target {
		return fmt.Errorf("incomplete programme: %d/%d", written, target)
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return out.Sync()
}
