package asr

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sort"
)

// PCM16Mono holds decoded 16-bit mono PCM audio samples normalized to [-1, 1].
type PCM16Mono struct {
	SampleRate int
	Samples    []float64
}

// ReadWAV16Mono parses a standard RIFF PCM 16-bit mono WAV file into float64 samples.
func ReadWAV16Mono(path string) (*PCM16Mono, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, fmt.Errorf("asr: invalid WAV header in %s", path)
	}

	var sampleRate int
	var channels int
	var bitsPerSample int
	var data []byte

	pos := 12
	for pos+8 <= len(b) {
		chunkID := string(b[pos : pos+4])
		chunkSize := int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
		pos += 8
		if pos+chunkSize > len(b) {
			chunkSize = len(b) - pos
		}
		switch chunkID {
		case "fmt ":
			if chunkSize >= 16 {
				channels = int(binary.LittleEndian.Uint16(b[pos+2 : pos+4]))
				sampleRate = int(binary.LittleEndian.Uint32(b[pos+4 : pos+8]))
				bitsPerSample = int(binary.LittleEndian.Uint16(b[pos+14 : pos+16]))
			}
		case "data":
			data = b[pos : pos+chunkSize]
		}
		pos += chunkSize
		if chunkSize%2 == 1 {
			pos++
		}
	}

	if sampleRate <= 0 || channels != 1 || bitsPerSample != 16 || len(data) < 2 {
		return nil, fmt.Errorf("asr: unsupported WAV format (sr=%d ch=%d bits=%d bytes=%d)", sampleRate, channels, bitsPerSample, len(data))
	}

	n := len(data) / 2
	samples := make([]float64, n)
	for i := 0; i < n; i++ {
		v := int16(binary.LittleEndian.Uint16(data[i*2 : i*2+2]))
		samples[i] = float64(v) / 32768.0
	}
	return &PCM16Mono{
		SampleRate: sampleRate,
		Samples:    samples,
	}, nil
}

// SegmentLevels returns (rmsDB, peakDB) in dBFS for the time span [startSec, endSec].
func (p *PCM16Mono) SegmentLevels(startSec, endSec float64) (rmsDB, peakDB float64) {
	if p == nil || len(p.Samples) == 0 || p.SampleRate <= 0 {
		return -60.0, -60.0
	}
	i0 := int(math.Round(startSec * float64(p.SampleRate)))
	i1 := int(math.Round(endSec * float64(p.SampleRate)))
	if i0 < 0 {
		i0 = 0
	}
	if i1 > len(p.Samples) {
		i1 = len(p.Samples)
	}
	if i1 <= i0 {
		return -60.0, -60.0
	}

	var sumSq float64
	var peak float64
	for i := i0; i < i1; i++ {
		v := p.Samples[i]
		sumSq += v * v
		av := math.Abs(v)
		if av > peak {
			peak = av
		}
	}
	rms := math.Sqrt(sumSq / float64(i1-i0))
	return linearToDBFS(rms), linearToDBFS(peak)
}

func linearToDBFS(v float64) float64 {
	if v <= 1e-6 {
		return -120.0
	}
	return 20.0 * math.Log10(v)
}

// robustBaseline returns (median, robustStd) of a slice of floats.
func robustBaseline(vals []float64) (median, scale float64) {
	if len(vals) == 0 {
		return -24.0, 4.0
	}
	cp := make([]float64, len(vals))
	copy(cp, vals)
	sort.Float64s(cp)
	median = cp[len(cp)/2]

	devs := make([]float64, len(cp))
	for i, v := range cp {
		devs[i] = math.Abs(v - median)
	}
	sort.Float64s(devs)
	mad := devs[len(devs)/2]
	scale = mad * 1.4826
	if scale < 2.5 {
		scale = 2.5
	}
	return median, scale
}
