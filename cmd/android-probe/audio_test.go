package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
)

func audioRequest(t *testing.T, in *bytes.Buffer, epoch, wall, refPTS, sigPTS int64, ref, sig []byte) {
	t.Helper()
	h := audioHeader{epoch, wall, refPTS, sigPTS, int32(len(ref) / 2), int32(len(sig) / 2)}
	if err := binary.Write(in, binary.BigEndian, h); err != nil {
		t.Fatal(err)
	}
	in.Write(ref)
	in.Write(sig)
}

func readAudioResults(t *testing.T, in *bytes.Buffer, n int) []audioResult {
	t.Helper()
	var out bytes.Buffer
	if err := runAudio(in, &out); err != io.EOF || out.Len() != 24*n {
		t.Fatal(err, out.Len())
	}
	result := make([]audioResult, n)
	if err := binary.Read(&out, binary.BigEndian, result); err != nil {
		t.Fatal(err)
	}
	return result
}

func noise(seconds int) []byte {
	samples := make([]byte, seconds*audioRate*2)
	rng := rand.New(rand.NewPCG(42, 12))
	for i := range samples {
		samples[i] = byte(rng.Uint32())
	}
	return samples
}

func TestAudioLockAndEpoch(t *testing.T) {
	var in bytes.Buffer
	data := noise(24)
	const sec = audioRate * 2
	add := func(epoch, now, at, pts, delta int64) {
		ref := data[(at+8)*sec : (at+16)*sec]
		sig := data[at*sec : (at+16)*sec]
		audioRequest(t, &in, epoch, now*1e6, pts*1e6, pts*1e6+delta, ref, sig)
	}
	add(0, 0, 0, 0, -5e6)
	add(0, 2, 0, 0, -5e6) // same PTS
	add(0, 4, 0, 2, -5e6) // frozen audio, moving PTS
	add(0, 6, 2, 2, -5e6)
	add(0, 8, 4, 4, -5e6)
	add(0, 29, 4, 4, -5e6)
	add(1, 30, 4, 4, -5e6)
	add(1, 32, 6, 6, -5e6)
	add(1, 34, 8, 8, -4_950_000)
	states := []int32{0, 0, 0, 1, 1, 2, 0, 1, 2}
	result := readAudioResults(t, &in, len(states))
	for i, r := range result {
		if r.State != states[i] || r.ResidualUs < 0 || r.ScorePPM < 0 || r.ScorePPM > 1e6 {
			t.Fatal(i, result)
		}
		if r.State == 1 && (math.Abs(float64(r.OffsetUs-3e6)) > 100 || r.ScorePPM < 990000) {
			t.Fatal(i, r)
		}
	}
	if result[1].ScorePPM != 0 || result[2].ScorePPM != 0 || result[8].ResidualUs < 49000 {
		t.Fatal(result)
	}
}

func TestAudioNegativeAndSilent(t *testing.T) {
	var in bytes.Buffer
	data := noise(18)
	const sec = audioRate * 2
	for i := 0; i < 4; i += 2 {
		audioRequest(t, &in, 5, int64(i)*1e6, int64(i)*1e6, int64(i)*1e6-123456,
			data[i*sec:(i+16)*sec], data[(i+12)*sec:(i+16)*sec])
	}
	silence := make([]byte, 3*sec)
	audioRequest(t, &in, 5, 23e6, 23e6, 23e6, silence, silence)
	audioRequest(t, &in, 6, 24e6, 0, 0, nil, nil)
	got := readAudioResults(t, &in, 4)
	if got[1].State != 1 || math.Abs(float64(got[1].OffsetUs+12_123_456)) > 100 || got[2].State != 2 || got[3].State != 0 {
		t.Fatal(got)
	}
}

func TestAudioFraming(t *testing.T) {
	for _, n := range []int32{-1, 1, 16*audioRate + 1} {
		var in, out bytes.Buffer
		binary.Write(&in, binary.BigEndian, audioHeader{RefCount: n})
		if err := runAudio(&in, &out); err == nil || err == io.EOF || out.Len() != 0 {
			t.Fatal(n, err)
		}
	}
}

func TestAudioStepAndRecovery(t *testing.T) {
	const sec = audioRate * 2
	data := noise(13)
	var in bytes.Buffer
	for i, delta := range []int64{0, 0, 400_000, 400_000, 400_000} {
		start := int64(i) * 2e6
		pcm := data[2*i*sec : (2*i+5)*sec]
		audioRequest(t, &in, 1, start, start, start+delta, pcm, pcm)
	}
	got := readAudioResults(t, &in, 5)
	for i, state := range []int32{0, 1, 2, 2, 1} {
		if got[i].State != state {
			t.Fatal(got)
		}
	}
	if got[4].OffsetUs != 400_000 {
		t.Fatal(got)
	}
}

func BenchmarkAudioPair(b *testing.B) {
	const n = audioRate * 16
	raw := noise(16)
	pcm := make([]float64, n)
	for i := range pcm {
		pcm[i] = float64(int16(binary.LittleEndian.Uint16(raw[2*i:]))) / 32768
	}
	for name, locked := range map[string]bool{"wide": false, "locked": true} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				obs, _ := matchPair(pcm, pcm, 0, 0, locked)
				if !obs.Valid {
					b.Fatal(obs)
				}
			}
		})
	}
}

// Opt-in local regression. Decode actual independent commentary tracks to
// PCM over pipes. No audio device, external network, or stored measurements.
func TestAudioKPL(t *testing.T) {
	if os.Getenv("INTERCUT_AUDIO_SAMPLES") != "1" {
		t.Skip("set INTERCUT_AUDIO_SAMPLES=1 for local KPL clips")
	}
	const sec = 2 * audioRate
	decode := func(pattern string, start int) []byte {
		paths, err := filepath.Glob(filepath.Join("..", "..", "data", "samples", pattern))
		if err != nil || len(paths) != 1 {
			t.Fatal(pattern, err)
		}
		b, err := exec.Command("ffmpeg", "-v", "error", "-nostdin", "-ss", strconv.Itoa(start), "-i", paths[0], "-t", "136", "-vn", "-ar", "16000", "-ac", "1", "-f", "s16le", "pipe:1").Output()
		if err != nil || len(b) < 136*sec {
			t.Fatal(pattern, err, len(b))
		}
		return b
	}
	ref := decode("*第一局.mp4", 900)
	// Timing bounds are independent of the sample-to-sample precision:
	// only check coarse agreement with the known edits to the recordings.
	// 时间 shares too little original audio in this passage for a safe cut.
	for name, wantMs := range map[string]int64{"可温": -102468, "奶盖": -94063, "时间": 0, "树叶": -96166} {
		t.Run(name, func(t *testing.T) {
			sig := decode("*"+name+" 1.mp4", 800)
			var in bytes.Buffer
			for i := 0; i <= 120; i += 2 {
				audioRequest(t, &in, 7, int64(i)*1e6, int64(900+i)*1e6, int64(800+i)*1e6, ref[i*sec:(i+16)*sec], sig[i*sec:(i+16)*sec])
			}
			got := readAudioResults(t, &in, 61)
			count := 0
			for _, r := range got {
				if r.State == 1 && (wantMs == 0 || math.Abs(float64(r.OffsetUs-wantMs*1000)) > 1e6/30) {
					t.Fatal("unsafe lock", r)
				}
				if r.State == 1 && r.ScorePPM > 0 {
					count++
				}
			}
			t.Logf("fresh locks=%d tail=%v", count, got[len(got)-3:])
			if wantMs != 0 && count == 0 {
				t.Error("no stable audio lock")
			}
		})
	}
}
