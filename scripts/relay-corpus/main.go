// Build cached, silent ASR and VAD tracks for prepare.py.
// Inputs are local file stems. FFmpeg never opens an output device.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strconv"
	"sync"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/director"
)

type span struct{ Start, End int64 }
type recording struct {
	ID           string
	Start        float64
	Seconds      int
	Segments     []director.Segment
	RMS          []float64
	Guard, Audit []span
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(paths []string) error {
	if len(paths) == 0 {
		return errors.New("usage: python scripts/relay-corpus/prepare.py [a b ...]")
	}
	cfg, err := asr.DefaultSidecarConfig()
	if err != nil {
		return err
	}
	server, err := asr.NewLiveSherpa(cfg, "data/sidecar/runtime/bin/sherpa-onnx-offline-websocket-server.exe")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); server.Run(ctx, func(s string) { fmt.Println(s) }) }()
	defer func() { cancel(); <-done }()
	var wg sync.WaitGroup
	slots := make(chan struct{}, 2)
	failures := make([]error, len(paths))
	for i, path := range paths {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			var r recording
			if err := r.extract(ctx, path, server, cfg); err != nil {
				failures[i] = fmt.Errorf("%s: %w", path, err)
			}
		})
	}
	wg.Wait()
	return errors.Join(failures...)
}

func rms(x []float32) float64 {
	var sum float64
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(x)))
}

func (r *recording) extract(ctx context.Context, path string, server *asr.LiveSherpa, cfg asr.SidecarConfig) error {
	b, err := os.ReadFile(path + ".input")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, r); err != nil {
		return err
	}
	if r.ID == "" || r.Seconds <= 0 || r.Start < 0 {
		return errors.New("invalid recording range")
	}
	data, err := exec.CommandContext(ctx, cfg.FFmpegPath, "-v", "error", "-ss", fmt.Sprintf("%.6f", r.Start), "-i", path+".mp4", "-t", strconv.Itoa(r.Seconds), "-vn", "-ac", "1", "-ar", "16000", "-f", "f32le", "pipe:1").Output()
	if err != nil {
		return err
	}
	if len(data) < r.Seconds*64000-2048 {
		return errors.New("short input")
	}
	pcm := make([]float32, len(data)/4)
	if err = binary.Read(bytes.NewReader(data), binary.LittleEndian, pcm); err != nil {
		return err
	}
	frames, err := asr.NewSileroFrames("data/sidecar/sherpa-onnx/lib/onnxruntime.dll", cfg.VADModelPath)
	if err != nil {
		return err
	}
	defer frames.Close()
	scores := make([]byte, (len(pcm)/512)*4)
	for i := 0; i+512 <= len(pcm); i += 512 {
		prob := frames.Probability(pcm[i : i+512])
		if !(prob >= 0 && prob <= 1) {
			return fmt.Errorf("invalid Silero frame at %d", i)
		}
		binary.LittleEndian.PutUint32(scores[i/512*4:], math.Float32bits(prob))
		r.RMS = append(r.RMS, rms(pcm[i:i+512]))
	}
	if err = os.WriteFile(path+".rawsil", scores, 0644); err != nil {
		return err
	}
	// Add probability tracks to older caches without regenerating ASR.
	if _, err = os.Stat(path + ".json"); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	for pass, opt := range [][3]float64{{.67, .30, .20}, {.43, .18, .12}, {.35, .18, .12}} {
		cfg.VADThreshold, cfg.MinSilenceSec, cfg.MinSpeechSec = opt[0], opt[1], opt[2]
		if err = r.detect(ctx, server, cfg, pcm, pass); err != nil {
			return err
		}
	}
	out, err := json.Marshal(r)
	if err != nil {
		return err
	}
	fmt.Println(path, len(r.Segments), len(r.Guard), len(r.Audit))
	return os.WriteFile(path+".json", out, 0644)
}

func (r *recording) detect(ctx context.Context, server *asr.LiveSherpa, cfg asr.SidecarConfig, pcm []float32, pass int) error {
	vad, err := asr.NewLiveVAD("data/sidecar/sherpa-onnx/lib/sherpa-onnx-c-api.dll", cfg)
	if err != nil {
		return err
	}
	defer vad.Close()
	shift := 0
	if pass == 2 {
		shift = 256
	}
	for i := shift; i+512 <= len(pcm); i += 512 {
		for _, s := range vad.Accept(pcm[i : i+512]) {
			a := s.Start + int64(shift)
			b := a + int64(len(s.Samples))
			switch pass {
			case 1:
				r.Guard = append(r.Guard, span{a, b})
				continue
			case 2:
				r.Audit = append(r.Audit, span{a, b})
				continue
			}
			// Bound individual RPCs under concurrent offline load. Never publish
			// recognition chunk boundaries as sentence starts or ends.
			var txt string
			for left := s.Samples; len(left) > 0; {
				n := min(len(left), 10*16000)
				var part string
				for range 3 {
					part, err = server.Recognize(ctx, left[:n])
					if err == nil {
						break
					}
				}
				if err != nil {
					return fmt.Errorf("ASR samples %d..%d: %w", a, b, err)
				}
				txt += part
				left = left[n:]
			}
			db := 20 * math.Log10(max(1e-6, rms(s.Samples)))
			dur := float64(b-a) / 16000
			clean := dur < cfg.MaxSpeechSec-.5
			r.Segments = append(r.Segments, director.Segment{
				CasterID: r.ID, StartMs: a / 16, EndMs: b / 16, SourceStart: a / 16, SourceEnd: b / 16,
				Text: txt, RMSdB: db, EnergyScore: min(2.5, min(2, max(0, (db+45)/25))+asr.KPLExcitementBonus(txt)),
				CleanStart: clean, CleanEnd: clean, IsAdOrFiller: asr.IsAdOrFillerText(txt, dur),
			})
		}
	}
	return nil
}
