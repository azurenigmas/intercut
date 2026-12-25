//go:build windows && (amd64 || arm64)

package main

import (
	"slices"
	"testing"
)

type fakeDragWarmupOps struct {
	events       []string
	coInitHR     uintptr
	createHR     uintptr
	createObj    uintptr
	gotCLSID     comGUID
	gotIID       comGUID
	releasedObj  uintptr
	releaseCount int
}

func (f *fakeDragWarmupOps) lockOSThread()   { f.events = append(f.events, "lock") }
func (f *fakeDragWarmupOps) unlockOSThread() { f.events = append(f.events, "unlock") }

func (f *fakeDragWarmupOps) coInitializeSTA() uintptr {
	f.events = append(f.events, "coinit")
	return f.coInitHR
}

func (f *fakeDragWarmupOps) coUninitialize() {
	f.events = append(f.events, "couninit")
}

func (f *fakeDragWarmupOps) createDropTargetHelper(clsid, iid *comGUID) (uintptr, uintptr) {
	f.events = append(f.events, "create")
	f.gotCLSID = *clsid
	f.gotIID = *iid
	return f.createObj, f.createHR
}

func (f *fakeDragWarmupOps) release(obj uintptr) uintptr {
	f.events = append(f.events, "release")
	f.releasedObj = obj
	f.releaseCount++
	return 0
}

func TestRunDragHelperWarmupLifecycle(t *testing.T) {
	const (
		sOK             = uintptr(0)
		sFalse          = uintptr(1)
		rpcEChangedMode = uintptr(0x80010106)
		eNoInterface    = uintptr(0x80004002)
		fakeObj         = uintptr(0x12345678)
	)

	cases := []struct {
		name        string
		coInitHR    uintptr
		createHR    uintptr
		createObj   uintptr
		wantHR      uintptr
		wantEvents  []string
		wantRelease uintptr
	}{
		{
			name:        "s_ok_releases_before_couninit",
			coInitHR:    sOK,
			createHR:    sOK,
			createObj:   fakeObj,
			wantHR:      sOK,
			wantEvents:  []string{"lock", "coinit", "create", "release", "couninit", "unlock"},
			wantRelease: fakeObj,
		},
		{
			name:        "s_false_balances_release_and_couninit",
			coInitHR:    sFalse,
			createHR:    sOK,
			createObj:   fakeObj,
			wantHR:      sOK,
			wantEvents:  []string{"lock", "coinit", "create", "release", "couninit", "unlock"},
			wantRelease: fakeObj,
		},
		{
			name:       "coinit_failure_skips_create_and_couninit",
			coInitHR:   rpcEChangedMode,
			createHR:   sOK,
			createObj:  fakeObj,
			wantHR:     rpcEChangedMode,
			wantEvents: []string{"lock", "coinit", "unlock"},
		},
		{
			name:       "create_failure_skips_release_and_balances_couninit",
			coInitHR:   sOK,
			createHR:   eNoInterface,
			createObj:  fakeObj,
			wantHR:     eNoInterface,
			wantEvents: []string{"lock", "coinit", "create", "couninit", "unlock"},
		},
		{
			name:       "nil_object_skips_release_and_balances_couninit",
			coInitHR:   sOK,
			createHR:   sOK,
			createObj:  0,
			wantHR:     sOK,
			wantEvents: []string{"lock", "coinit", "create", "couninit", "unlock"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ops := &fakeDragWarmupOps{
				coInitHR:  tc.coInitHR,
				createHR:  tc.createHR,
				createObj: tc.createObj,
			}
			gotHR := runDragHelperWarmup(ops)
			if gotHR != tc.wantHR {
				t.Fatalf("hr = %#x, want %#x", gotHR, tc.wantHR)
			}
			if !slices.Equal(ops.events, tc.wantEvents) {
				t.Fatalf("events = %v, want %v", ops.events, tc.wantEvents)
			}
			if tc.wantRelease != 0 {
				if ops.releaseCount != 1 || ops.releasedObj != tc.wantRelease {
					t.Fatalf("release = (%d, %#x), want (1, %#x)", ops.releaseCount, ops.releasedObj, tc.wantRelease)
				}
				if ops.gotCLSID != clsidDragDropHelper {
					t.Fatalf("CLSID = %+v, want %+v", ops.gotCLSID, clsidDragDropHelper)
				}
				if ops.gotIID != iidDropTargetHelper {
					t.Fatalf("IID = %+v, want %+v", ops.gotIID, iidDropTargetHelper)
				}
			} else if ops.releaseCount != 0 {
				t.Fatalf("unexpected release count %d", ops.releaseCount)
			}
		})
	}
}

func TestWin32DragHelperWarmupBalancesSTA(t *testing.T) {
	done := make(chan uintptr, 1)
	go func() {
		done <- runDragHelperWarmup(win32DragHelperWarmupOps{})
	}()
	hr := <-done
	if comFailed(hr) {
		t.Fatalf("win32 drag helper warmup failed: HRESULT %#08x", uint32(hr))
	}
}
