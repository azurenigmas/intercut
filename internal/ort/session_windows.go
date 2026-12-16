// Package ort binds fixed-shape float32 CPU models used by the local
// vision and speech analyzers. Each session owns its tensors and runtime.
package ort

import (
	"errors"
	"path/filepath"
	"runtime"
	"syscall"

	"github.com/ebitengine/purego"
)

type Tensor struct {
	Name  string
	Data  []float32
	Shape []int64
}

// A session and its buffers must only be used by one goroutine at a time.
type Session struct {
	run     func() bool
	release func()
}

func (s *Session) Run() bool {
	return s != nil && s.run != nil && s.run()
}

func (s *Session) Close() {
	if s != nil && s.release != nil {
		s.release()
		s.run, s.release = nil, nil
	}
}

func Open(path string, model []byte, inputs, outputs []Tensor) (*Session, error) {
	if len(model) == 0 || len(inputs) == 0 || len(outputs) == 0 {
		return nil, errors.New("empty ONNX model or bindings")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	dll, err := syscall.LoadDLL(path)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			dll.Release()
		}
	}()
	proc, err := dll.FindProc("OrtGetApiBase")
	if err != nil {
		return nil, err
	}
	var base func() *uintptr
	purego.RegisterFunc(&base, proc.Addr())
	var getAPI func(uint32) *[101]uintptr
	purego.RegisterFunc(&getAPI, *base())
	api := getAPI(12)
	if api == nil {
		return nil, errors.New("ONNX Runtime API v12 unavailable")
	}

	// Prefix of Microsoft's append-only OrtApi v12 (onnxruntime_c_api.h).
	var createEnv func(int32, string, *uintptr) uintptr
	var createSession func(uintptr, *byte, uintptr, uintptr, *uintptr) uintptr
	var run func(uintptr, uintptr, **byte, *uintptr, uintptr, **byte, uintptr, *uintptr) uintptr
	var options func(*uintptr) uintptr
	var threads func(uintptr, int32) uintptr
	var tensor func(uintptr, *float32, uintptr, *int64, uintptr, int32, *uintptr) uintptr
	var cpu func(int32, int32, *uintptr) uintptr
	var freeEnv, freeStatus, freeMem, freeSession, freeValue, freeOpts func(uintptr)
	for i, f := range map[int]any{3: &createEnv, 8: &createSession, 9: &run, 10: &options, 24: &threads, 49: &tensor, 69: &cpu,
		92: &freeEnv, 93: &freeStatus, 94: &freeMem, 95: &freeSession, 96: &freeValue, 100: &freeOpts} {
		purego.RegisterFunc(f, api[i])
	}
	success := func(status uintptr) bool {
		if status != 0 {
			freeStatus(status)
			return false
		}
		return true
	}
	var env, opts, session, mem uintptr
	var pins runtime.Pinner
	values := make([]uintptr, len(inputs)+len(outputs))
	names := make([]*byte, len(values))
	release := func() {
		for _, v := range values {
			if v != 0 {
				freeValue(v)
			}
		}
		pins.Unpin()
		if session != 0 {
			freeSession(session)
		}
		if env != 0 {
			freeEnv(env)
		}
	}
	defer func() {
		if !ok {
			release()
		}
	}()
	if !success(createEnv(3, "intercut", &env)) || !success(options(&opts)) {
		return nil, errors.New("cannot initialize ONNX Runtime")
	}
	defer freeOpts(opts)
	if !success(threads(opts, 1)) || !success(createSession(env, &model[0], uintptr(len(model)), opts, &session)) {
		return nil, errors.New("cannot create ONNX CPU session")
	}
	if !success(cpu(1, 0, &mem)) {
		return nil, errors.New("cannot initialize ONNX CPU memory")
	}
	defer freeMem(mem)
	for i := range values {
		var t Tensor
		if i < len(inputs) {
			t = inputs[i]
		} else {
			t = outputs[i-len(inputs)]
		}
		n := len(t.Data)
		for _, dim := range t.Shape {
			if dim <= 0 || int64(n)%dim != 0 {
				return nil, errors.New("invalid ONNX tensor shape")
			}
			n /= int(dim)
		}
		if n != 1 || len(t.Shape) == 0 || t.Name == "" {
			return nil, errors.New("invalid ONNX tensor binding")
		}
		names[i], err = syscall.BytePtrFromString(t.Name)
		if err != nil {
			return nil, err
		}
		pins.Pin(&t.Data[0])
		if !success(tensor(mem, &t.Data[0], uintptr(len(t.Data)*4), &t.Shape[0], uintptr(len(t.Shape)), 1, &values[i])) {
			return nil, errors.New("cannot bind ONNX tensor " + t.Name)
		}
	}
	split := len(inputs)
	ok = true
	return &Session{
		run: func() bool {
			status := run(session, 0, &names[0], &values[0], uintptr(split), &names[split], uintptr(len(values)-split), &values[split])
			runtime.KeepAlive(names)
			return success(status)
		},
		release: func() { release(); dll.Release() },
	}, nil
}
