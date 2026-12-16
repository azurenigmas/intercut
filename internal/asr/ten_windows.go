package asr

import (
	"errors"
	"math"
	"path/filepath"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// TEN supplies frame probabilities only. Silero remains responsible for
// segmentation and recognition. Each microphone has its own recurrent state.
type FrameVAD struct {
	dll     syscall.Handle
	state   uintptr
	process func(uintptr, *int16, uintptr, *float32, *int32) int32
	destroy func(*uintptr) int32
	pcm     [256]int16
}

func NewFrameVAD(path string) (*FrameVAD, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	name, err := syscall.UTF16PtrFromString(abs)
	if err != nil {
		return nil, err
	}
	load := syscall.NewLazyDLL("kernel32.dll").NewProc("LoadLibraryExW")
	const searchLocalAndSystem = 0x100 | 0x1000
	h, _, loadErr := load.Call(uintptr(unsafe.Pointer(name)), 0, searchLocalAndSystem)
	if h == 0 {
		return nil, loadErr
	}
	v := &FrameVAD{dll: syscall.Handle(h)}
	var create func(*uintptr, uintptr, float32) int32
	for name, fn := range map[string]any{"ten_vad_create": &create, "ten_vad_process": &v.process, "ten_vad_destroy": &v.destroy} {
		addr, err := syscall.GetProcAddress(v.dll, name)
		if err != nil {
			v.Close()
			return nil, err
		}
		purego.RegisterFunc(fn, addr)
	}
	if create(&v.state, 256, .5) != 0 || v.state == 0 {
		v.Close()
		return nil, errors.New("TEN VAD initialization failed")
	}
	return v, nil
}

// Probability accepts one 16 ms mono frame at 16 kHz. A failed frame
// blocks the seam instead of certifying silence.
func (v *FrameVAD) Probability(samples []float32) float32 {
	if len(samples) != len(v.pcm) || v.state == 0 {
		return float32(math.NaN())
	}
	for i, x := range samples {
		v.pcm[i] = int16(max(-32768, min(32767, math.Round(float64(x)*32768))))
	}
	var p float32
	var flag int32
	if v.process(v.state, &v.pcm[0], 256, &p, &flag) != 0 || !(p >= 0 && p <= 1) {
		return float32(math.NaN())
	}
	return p
}

func (v *FrameVAD) Close() {
	if v.state != 0 {
		v.destroy(&v.state)
		v.state = 0
	}
	if v.dll != 0 {
		syscall.FreeLibrary(v.dll)
		v.dll = 0
	}
}
