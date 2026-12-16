package asr

import (
	"fmt"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

type vadModel struct {
	path                             *byte
	threshold, minSilence, minSpeech float32
	window                           int32
	maxSpeech                        float32
}
type vadConfig struct {
	silero        vadModel
	rate, threads int32
	provider      *byte
	debug         int32
	ten           vadModel
}
type nativeSpeech struct {
	start int64
	pcm   *float32
	count int32
}
type dllVAD struct {
	handle          syscall.Handle
	vad             uintptr
	accept          func(uintptr, *float32, int32)
	empty, detected func(uintptr) int32
	front           func(uintptr) *nativeSpeech
	pop, destroy    func(uintptr)
	free            func(*nativeSpeech)
}

func NewLiveVAD(path string, cfg SidecarConfig) (SpeechDetector, error) {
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
	h, _, callErr := load.Call(uintptr(unsafe.Pointer(name)), 0, searchLocalAndSystem)
	if h == 0 {
		return nil, callErr
	}
	d := &dllVAD{handle: syscall.Handle(h)}
	var create func(*vadConfig, float32) uintptr
	bindings := map[string]any{
		"CreateVoiceActivityDetector": &create, "DestroyVoiceActivityDetector": &d.destroy,
		"VoiceActivityDetectorAcceptWaveform": &d.accept, "VoiceActivityDetectorEmpty": &d.empty,
		"VoiceActivityDetectorDetected": &d.detected, "VoiceActivityDetectorFront": &d.front,
		"VoiceActivityDetectorPop": &d.pop, "DestroySpeechSegment": &d.free,
	}
	for n, dst := range bindings {
		addr, err := syscall.GetProcAddress(d.handle, "SherpaOnnx"+n)
		if err != nil {
			d.Close()
			return nil, err
		}
		purego.RegisterFunc(dst, addr)
	}
	model, err := filepath.Abs(cfg.VADModelPath)
	if err != nil {
		d.Close()
		return nil, err
	}
	// The Sherpa ABI takes narrow UTF-8 strings, not Windows UTF-16.
	modelName, _ := syscall.BytePtrFromString(model)
	provider, _ := syscall.BytePtrFromString("cpu")
	opt := vadConfig{silero: vadModel{
		path: modelName, threshold: float32(cfg.VADThreshold), minSilence: float32(cfg.MinSilenceSec),
		minSpeech: float32(cfg.MinSpeechSec), window: 512, maxSpeech: float32(cfg.MaxSpeechSec),
	}, rate: 16000, threads: 1, provider: provider}
	d.vad = create(&opt, 64)
	runtime.KeepAlive(opt)
	if d.vad == 0 {
		d.Close()
		return nil, fmt.Errorf("Silero VAD initialization failed")
	}
	return d, nil
}

func (d *dllVAD) Accept(samples []float32) []LiveSpeech {
	if len(samples) == 0 {
		return nil
	}
	d.accept(d.vad, &samples[0], int32(len(samples)))
	var out []LiveSpeech
	for d.empty(d.vad) == 0 {
		seg := d.front(d.vad)
		if seg != nil {
			out = append(out, LiveSpeech{seg.start, append([]float32(nil), unsafe.Slice(seg.pcm, seg.count)...)})
			d.free(seg)
		}
		d.pop(d.vad)
	}
	return out
}
func (d *dllVAD) Speaking() bool { return d.detected(d.vad) != 0 }
func (d *dllVAD) Close() {
	if d.vad != 0 {
		d.destroy(d.vad)
		d.vad = 0
	}
	if d.handle != 0 {
		_ = syscall.FreeLibrary(d.handle)
		d.handle = 0
	}
}
