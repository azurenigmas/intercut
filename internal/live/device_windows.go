package live

import (
	"context"
	"fmt"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/azurenigmas/intercut/internal/media"
)

type audioGUID struct {
	a    uint32
	b, c uint16
	d    [8]byte
}

var (
	audioEnumeratorClass = audioGUID{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	audioEnumeratorIID   = audioGUID{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	audioClientIID       = audioGUID{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	audioCaptureIID      = audioGUID{0xc8adbd64, 0xe71e, 0x48a0, [8]byte{0xa4, 0xde, 0x18, 0x5c, 0x39, 0x5c, 0xd3, 0x17}}
)

func audioNative(address uintptr) unsafe.Pointer { return *(*unsafe.Pointer)(unsafe.Pointer(&address)) }

//go:uintptrescapes
func audioCall(object uintptr, method int, args ...uintptr) uintptr {
	vtable := *(*uintptr)(audioNative(object))
	function := *(*uintptr)(unsafe.Add(audioNative(vtable), method*int(unsafe.Sizeof(uintptr(0)))))
	p := make([]uintptr, len(args)+1)
	p[0] = object
	copy(p[1:], args)
	hr, _, _ := syscall.SyscallN(function, p...)
	return hr
}

func audioResult(label string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("%s HRESULT %#08x", label, uint32(hr))
	}
	return nil
}

func (s *Session) measureDevice() {
	if err := s.captureDevice(s.ctx); err != nil && s.ctx.Err() == nil {
		s.event("device_error", "detail", err.Error())
	}
}

// captureDevice uses the default render endpoint in WASAPI loopback mode.
// Like the MyGo output, COM lives on one locked OS thread.
func (s *Session) captureDevice(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ole := syscall.NewLazyDLL("ole32.dll")
	hr, _, _ := ole.NewProc("CoInitializeEx").Call(0, 0)
	if err := audioResult("CoInitializeEx", hr); err != nil {
		return err
	}
	defer ole.NewProc("CoUninitialize").Call()
	var enumerator, endpoint, client, capture uintptr
	hr, _, _ = ole.NewProc("CoCreateInstance").Call(uintptr(unsafe.Pointer(&audioEnumeratorClass)), 0, 0x17,
		uintptr(unsafe.Pointer(&audioEnumeratorIID)), uintptr(unsafe.Pointer(&enumerator)))
	if err := audioResult("MMDeviceEnumerator", hr); err != nil {
		return err
	}
	defer audioCall(enumerator, 2)
	if err := audioResult("GetDefaultAudioEndpoint", audioCall(enumerator, 4, 0, 0, uintptr(unsafe.Pointer(&endpoint)))); err != nil {
		return err
	}
	defer audioCall(endpoint, 2)
	if err := audioResult("IMMDevice.Activate", audioCall(endpoint, 3, uintptr(unsafe.Pointer(&audioClientIID)), 0x17, 0, uintptr(unsafe.Pointer(&client)))); err != nil {
		return err
	}
	defer audioCall(client, 2)
	var mix *byte
	if err := audioResult("IAudioClient.GetMixFormat", audioCall(client, 8, uintptr(unsafe.Pointer(&mix)))); err != nil {
		return err
	}
	defer ole.NewProc("CoTaskMemFree").Call(uintptr(unsafe.Pointer(mix)))
	f := unsafe.Pointer(mix)
	channels := int(*(*uint16)(unsafe.Add(f, 2)))
	rate := int(*(*uint32)(unsafe.Add(f, 4)))
	stride := int(*(*uint16)(unsafe.Add(f, 12)))
	bits := int(*(*uint16)(unsafe.Add(f, 14)))
	format := *(*uint16)(f)
	if format == 0xfffe {
		format = uint16(*(*uint32)(unsafe.Add(f, 24)))
	}
	if rate != media.LiveRate || channels < 1 || (format != 3 || bits != 32) && (format != 1 || bits != 16) {
		return fmt.Errorf("unsupported loopback mix format %d Hz, %d channels, %d bit, tag %d", rate, channels, bits, format)
	}
	const loopback = 0x20000
	if err := audioResult("IAudioClient.Initialize(loopback)", audioCall(client, 3, 0, loopback, 200000, 0, uintptr(f), 0)); err != nil {
		return err
	}
	if err := audioResult("IAudioCaptureClient", audioCall(client, 14, uintptr(unsafe.Pointer(&audioCaptureIID)), uintptr(unsafe.Pointer(&capture)))); err != nil {
		return err
	}
	defer audioCall(capture, 2)
	if err := audioResult("IAudioClient.Start", audioCall(client, 10)); err != nil {
		return err
	}
	defer audioCall(client, 11)

	kernel := syscall.NewLazyDLL("kernel32.dll")
	var frequency, counter int64
	kernel.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&frequency)))
	kernel.NewProc("QueryPerformanceCounter").Call(uintptr(unsafe.Pointer(&counter)))
	if frequency <= 0 {
		return fmt.Errorf("QPC unavailable")
	}
	anchor := time.Now()
	anchor100ns := (counter/frequency)*10000000 + (counter%frequency)*10000000/frequency
	tick := time.NewTicker(8 * time.Millisecond)
	defer tick.Stop()
	var start time.Time
	var nextMeasure time.Time
	var samples []float32
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
		}
		for {
			var available uint32
			if err := audioResult("GetNextPacketSize", audioCall(capture, 5, uintptr(unsafe.Pointer(&available)))); err != nil {
				return err
			}
			if available == 0 {
				break
			}
			var data *byte
			var frames, flags uint32
			var device, qpc uint64
			hr := audioCall(capture, 3, uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&frames)), uintptr(unsafe.Pointer(&flags)),
				uintptr(unsafe.Pointer(&device)), uintptr(unsafe.Pointer(&qpc)))
			if err := audioResult("IAudioCaptureClient.GetBuffer", hr); err != nil {
				return err
			}
			stamp := anchor.Add(time.Duration(int64(qpc)-anchor100ns) * 100)
			if flags&5 != 0 {
				samples = samples[:0]
			}
			if flags&4 == 0 && qpc != 0 {
				if len(samples) == 0 {
					start = stamp
				}
				for i := 0; i < int(frames); i++ {
					var mono float32
					if flags&2 == 0 && data != nil {
						n := min(channels, 2)
						for c := 0; c < n; c++ {
							p := unsafe.Add(unsafe.Pointer(data), i*stride+c*(bits/8))
							if format == 3 {
								mono += *(*float32)(p)
							} else {
								mono += float32(*(*int16)(p)) / 32768
							}
						}
						mono /= float32(n)
					}
					samples = append(samples, mono)
				}
			}
			if err := audioResult("IAudioCaptureClient.ReleaseBuffer", audioCall(capture, 4, uintptr(frames))); err != nil {
				return err
			}
		}
		if len(samples) >= media.LiveRate/8 {
			if time.Now().After(nextMeasure) {
				rough := s.heard.Load() - int64(time.Since(start).Seconds()*media.LiveRate)
				if s.meter.match(start, samples, rough) {
					nextMeasure = time.Now().Add(450 * time.Millisecond)
				}
			}
			samples = samples[:0]
		}
	}
}
