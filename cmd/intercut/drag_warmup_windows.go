//go:build windows && (amd64 || arm64)

package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

const (
	coinitApartmentThreaded = 0x2        // COINIT_APARTMENTTHREADED (STA)
	clsctxInprocServer      = 0x1        // CLSCTX_INPROC_SERVER
	comEFail                = 0x80004005 // E_FAIL
)

// comGUID matches the Windows GUID layout (16 bytes).
type comGUID struct {
	data1 uint32
	data2 uint16
	data3 uint16
	data4 [8]byte
}

// CLSID_DragDropHelper and IID_IDropTargetHelper match MyGo v1.0.0-beta.15
// internal/windows/surface_drag.go (dragHelper).
var (
	clsidDragDropHelper = comGUID{
		data1: 0x4657278a,
		data2: 0x411b,
		data3: 0x11d2,
		data4: [8]byte{0x83, 0x9a, 0x00, 0xc0, 0x4f, 0xd9, 0x18, 0xd0},
	}
	iidDropTargetHelper = comGUID{
		data1: 0x4657278b,
		data2: 0x411b,
		data3: 0x11d2,
		data4: [8]byte{0x83, 0x9a, 0x00, 0xc0, 0x4f, 0xd9, 0x18, 0xd0},
	}
)

var (
	dragHelperWarmupStarted atomic.Bool

	warmupKernel32   = syscall.NewLazyDLL("kernel32.dll") // KnownDLL
	warmupOLE32Once  sync.Once
	warmupOLE32OK    bool
	warmupCoInitEx   *syscall.LazyProc
	warmupCoUninit   *syscall.LazyProc
	warmupCoCreate   *syscall.LazyProc
	warmupOLE32Bound *syscall.LazyDLL
)

// startDragHelperWarmup starts a single independent STA goroutine to trigger
// one-time system loading of the drag-and-drop helper COM server off the main
// thread. It never blocks, waits, retains COM pointers, registers drop targets,
// or creates windows. Any failure silently falls back to MyGo's normal path.
func startDragHelperWarmup() {
	if !dragHelperWarmupStarted.CompareAndSwap(false, true) {
		return
	}
	go runDragHelperWarmup(win32DragHelperWarmupOps{})
}

type dragHelperWarmupOps interface {
	lockOSThread()
	unlockOSThread()
	coInitializeSTA() uintptr
	coUninitialize()
	createDropTargetHelper(clsid, iid *comGUID) (uintptr, uintptr)
	release(obj uintptr) uintptr
}

func comFailed(hr uintptr) bool { return int32(uint32(hr)) < 0 }

func runDragHelperWarmup(ops dragHelperWarmupOps) uintptr {
	ops.lockOSThread()
	defer ops.unlockOSThread()

	// Both S_OK (0) and S_FALSE (1) require a matching CoUninitialize on the
	// same locked OS thread; failed HRESULTs must not uninitialize.
	if hr := ops.coInitializeSTA(); comFailed(hr) {
		return hr
	}
	defer ops.coUninitialize()

	clsid := clsidDragDropHelper
	iid := iidDropTargetHelper
	obj, hr := ops.createDropTargetHelper(&clsid, &iid)
	if !comFailed(hr) && obj != 0 {
		ops.release(obj)
	}
	return hr
}

func loadWarmupOLE32() bool {
	warmupOLE32Once.Do(func() {
		getSysDir := warmupKernel32.NewProc("GetSystemDirectoryW")
		if getSysDir.Find() != nil {
			return
		}
		buf := make([]uint16, syscall.MAX_PATH)
		n, _, _ := getSysDir.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
		if n == 0 {
			return
		}
		if int(n) > len(buf) {
			buf = make([]uint16, n)
			n, _, _ = getSysDir.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
			if n == 0 || int(n) >= len(buf) {
				return
			}
		}
		sysDir := syscall.UTF16ToString(buf[:n])
		if sysDir == "" {
			return
		}
		warmupOLE32Bound = syscall.NewLazyDLL(sysDir + `\ole32.dll`)
		warmupCoInitEx = warmupOLE32Bound.NewProc("CoInitializeEx")
		warmupCoUninit = warmupOLE32Bound.NewProc("CoUninitialize")
		warmupCoCreate = warmupOLE32Bound.NewProc("CoCreateInstance")
		warmupOLE32OK = warmupCoInitEx.Find() == nil &&
			warmupCoUninit.Find() == nil &&
			warmupCoCreate.Find() == nil
	})
	return warmupOLE32OK
}

type win32DragHelperWarmupOps struct{}

func (win32DragHelperWarmupOps) lockOSThread()   { runtime.LockOSThread() }
func (win32DragHelperWarmupOps) unlockOSThread() { runtime.UnlockOSThread() }

func (win32DragHelperWarmupOps) coInitializeSTA() uintptr {
	if !loadWarmupOLE32() {
		return comEFail
	}
	hr, _, _ := warmupCoInitEx.Call(0, coinitApartmentThreaded)
	return hr
}

func (win32DragHelperWarmupOps) coUninitialize() {
	warmupCoUninit.Call()
}

func (win32DragHelperWarmupOps) createDropTargetHelper(clsid, iid *comGUID) (uintptr, uintptr) {
	var obj uintptr
	hr, _, _ := warmupCoCreate.Call(
		uintptr(unsafe.Pointer(clsid)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(iid)),
		uintptr(unsafe.Pointer(&obj)),
	)
	return obj, hr
}

// comNative converts a foreign (COM/OS) address into an unsafe.Pointer.
// Only pass addresses outside the Go heap.
func comNative(addr uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&addr))
}

func (win32DragHelperWarmupOps) release(obj uintptr) uintptr {
	if obj == 0 {
		return 0
	}
	vtbl := *(*uintptr)(comNative(obj))
	if vtbl == 0 {
		return 0
	}
	releaseFn := *(*uintptr)(unsafe.Add(comNative(vtbl), 2*int(unsafe.Sizeof(uintptr(0)))))
	if releaseFn == 0 {
		return 0
	}
	r, _, _ := syscall.SyscallN(releaseFn, obj)
	return r
}
