package shell

import (
	"slices"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func stageCastors() []config.Caster {
	return []config.Caster{testCaster("id-a", "甲"), testCaster("id-b", "乙"), testCaster("id-c", "丙")}
}

func TestStageSteerSkipKey(t *testing.T) {
	t.Run("accepted hint and repeat", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, stageCastors()...)
		defer tt.Close()
		fake := &fakeReplay{skipAck: live.SkipAck{Accepted: true}}
		hookReplay(t, st, fake, nil)

		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 1 {
			t.Fatalf("RequestSkipCurrent calls = %d, want 1", fake.skipCalls)
		}
		if st.SteerHint.Peek() != "句末换人" {
			t.Fatalf("SteerHint = %q", st.SteerHint.Peek())
		}
		tt.Advance(50 * time.Millisecond)
		if !tt.HasText("句末换人") {
			t.Fatalf("missing stage hint: %v", tt.Texts())
		}
		// A new press triggers once; its auto-repeat does not.
		tt.KeyPress(0, ui.KeyN)
		if fake.skipCalls != 2 {
			t.Fatalf("second press calls = %d, want 2", fake.skipCalls)
		}
		tt.KeyRepeat(0, ui.KeyN)
		if fake.skipCalls != 2 {
			t.Fatalf("KeyRepeat triggered another skip: %d", fake.skipCalls)
		}
		tt.KeyRelease(0, ui.KeyN)
		if fake.skipCalls != 2 {
			t.Fatalf("KeyRelease triggered a skip: %d", fake.skipCalls)
		}

		// Source change clears the hint immediately.
		st.PlayingSource.Set("id-b")
		tt.Advance(50 * time.Millisecond)
		if st.SteerHint.Peek() != "" {
			t.Fatalf("SteerHint survived a source change: %q", st.SteerHint.Peek())
		}
		// Accepted hint expires after 2.5s.
		tt.Key(0, ui.KeyN)
		if st.SteerHint.Peek() == "" {
			t.Fatal("hint not re-armed")
		}
		tt.Advance(2600 * time.Millisecond)
		if st.SteerHint.Peek() != "" {
			t.Fatalf("SteerHint did not expire: %q", st.SteerHint.Peek())
		}
		assertNoUntracked(t, tt)
	})

	t.Run("rejected toast", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, stageCastors()...)
		defer tt.Close()
		fake := &fakeReplay{skipAck: live.SkipAck{Accepted: false, Reason: "已固定主播，请先取消置顶"}}
		hookReplay(t, st, fake, nil)
		tt.Key(0, ui.KeyN)
		tt.Advance(100 * time.Millisecond)
		if fake.skipCalls != 1 || st.SteerHint.Peek() != "" {
			t.Fatalf("skip=%d hint=%q", fake.skipCalls, st.SteerHint.Peek())
		}
		if !tt.HasText("已固定主播，请先取消置顶") || tt.HasText("句末换人") {
			t.Fatalf("rejected toast texts: %v", tt.Texts())
		}
	})

	t.Run("gates", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, stageCastors()...)
		defer tt.Close()
		fake := &fakeReplay{skipAck: live.SkipAck{Accepted: true}}
		hookReplay(t, st, fake, nil)

		// Popover open blocks the shortcut.
		st.setPopover(PopoverDelay)
		tt.Advance(50 * time.Millisecond)
		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 0 {
			t.Fatalf("N fired with a popover open: %d", fake.skipCalls)
		}
		st.setPopover(PopoverNone)
		tt.Advance(50 * time.Millisecond)

		// Direct playback has no delayed director to steer.
		st.Monitor.Set(live.ProgramMonitor{Direct: true, AppliedDelay: 30})
		tt.Advance(50 * time.Millisecond)
		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 0 {
			t.Fatalf("N fired in direct playback: %d", fake.skipCalls)
		}
		st.Monitor.Set(live.ProgramMonitor{AppliedDelay: 30})
		tt.Advance(50 * time.Millisecond)

		// Leaving live state blocks N.
		st.hasPicture.Set(false)
		tt.Advance(50 * time.Millisecond)
		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 0 {
			t.Fatalf("N fired without live picture: %d", fake.skipCalls)
		}
		st.hasPicture.Set(true)
		tt.Advance(50 * time.Millisecond)

		// Text focus blocks N.
		st.setDock(true, true)
		tt.Advance(200 * time.Millisecond)
		click(t, tt, "添加链接")
		tt.Advance(100 * time.Millisecond)
		if !tt.Focused("直播间链接") {
			t.Fatalf("link input did not take focus: %v", tt.Texts())
		}
		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 0 {
			t.Fatalf("N fired while text had focus: %d", fake.skipCalls)
		}
	})

	t.Run("single source", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, testCaster("id-a", "甲"))
		defer tt.Close()
		fake := &fakeReplay{skipAck: live.SkipAck{Accepted: true}}
		hookReplay(t, st, fake, nil)
		tt.Key(0, ui.KeyN)
		if fake.skipCalls != 0 {
			t.Fatalf("N fired with a single source: %d", fake.skipCalls)
		}
	})
}

func TestStageSteerHoldFocus(t *testing.T) {
	casters := func() []config.Caster {
		muted := testCaster("id-muted", "静音")
		muted.Muted = true
		disabled := testCaster("id-disabled", "停用")
		disabled.Enabled = false
		official := testCaster("id-official", "官方")
		official.IsOfficial = true
		return []config.Caster{official, muted, disabled,
			testCaster("id-a", "甲"), testCaster("id-b", "乙"), testCaster("id-c", "丙"), testCaster("id-d", "丁")}
	}

	t.Run("targets exclude official muted and disabled", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, casters()...)
		defer tt.Close()
		if got := st.focusTargets(); !slices.Equal(got, []string{"id-a", "id-b", "id-c", "id-d"}) {
			t.Fatalf("focusTargets = %v", got)
		}
		_ = tt
	})

	t.Run("hold and release", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, casters()...)
		defer tt.Close()
		fake := &fakeReplay{}
		hookReplay(t, st, fake, nil)

		for i, key := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4} {
			want := []string{"id-a", "id-b", "id-c", "id-d"}[i]
			tt.KeyPress(0, key)
			tt.Advance(30 * time.Millisecond)
			if st.TempFocus.Peek() != want {
				t.Fatalf("key %d TempFocus = %q, want %q", i+1, st.TempFocus.Peek(), want)
			}
			if len(fake.focusCalls) == 0 || fake.focusCalls[len(fake.focusCalls)-1] != want {
				t.Fatalf("key %d SetTempFocus calls = %v", i+1, fake.focusCalls)
			}
			if i == 0 && !tt.HasText("聚焦 · 甲") {
				t.Fatalf("missing focus pill: %v", tt.Texts())
			}
			tt.KeyRelease(0, key)
			tt.Advance(30 * time.Millisecond)
			if st.TempFocus.Peek() != "" {
				t.Fatalf("key %d release left TempFocus %q", i+1, st.TempFocus.Peek())
			}
			if len(fake.releaseCalls) == 0 || fake.releaseCalls[len(fake.releaseCalls)-1].Caster != want {
				t.Fatalf("key %d ReleaseTempFocus calls = %v", i+1, fake.releaseCalls)
			}
		}

		// Switching keys releases the old lease before taking the new one.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		tt.KeyRelease(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		tt.KeyPress(0, ui.Key2)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "id-b" || fake.focusCalls[len(fake.focusCalls)-1] != "id-b" {
			t.Fatalf("switch TempFocus=%q calls=%v", st.TempFocus.Peek(), fake.focusCalls)
		}
		lastRelease := fake.releaseCalls[len(fake.releaseCalls)-1]
		if lastRelease.Caster != "id-a" {
			t.Fatalf("switch released %q, want previous id-a", lastRelease.Caster)
		}
		tt.KeyRelease(0, ui.Key2)
		tt.Advance(30 * time.Millisecond)

		// Window blur clears held keys and releases the lease.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "id-a" {
			t.Fatalf("re-arm TempFocus = %q", st.TempFocus.Peek())
		}
		tt.SetFocused(false)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("window blur left TempFocus %q", st.TempFocus.Peek())
		}
		tt.SetFocused(true)
		tt.KeyRelease(0, ui.Key1)

		// The 30 second cap releases a lease that is still held.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "id-a" {
			t.Fatal("focus not re-armed for the cap check")
		}
		tt.Advance(30 * time.Second)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("30s cap left TempFocus %q", st.TempFocus.Peek())
		}
		tt.KeyRelease(0, ui.Key1)
		assertNoUntracked(t, tt)
	})

	t.Run("gates release", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, casters()...)
		defer tt.Close()
		fake := &fakeReplay{}
		hookReplay(t, st, fake, nil)

		// Opening a popover releases.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() == "" {
			t.Fatal("focus not held before popover")
		}
		st.setPopover(PopoverDelay)
		tt.Advance(50 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("popover left TempFocus %q", st.TempFocus.Peek())
		}
		st.setPopover(PopoverNone)
		tt.KeyRelease(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)

		// Pinning any caster releases and blocks new focus.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() == "" {
			t.Fatal("focus not held before pin")
		}
		if err := st.changeCaster("id-b", func(c *config.Caster) { c.Pinned = true }); err != nil {
			t.Fatal(err)
		}
		tt.Advance(50 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("pin left TempFocus %q", st.TempFocus.Peek())
		}
		before := len(fake.focusCalls)
		tt.KeyRelease(0, ui.Key1)
		tt.KeyPress(0, ui.Key2)
		tt.Advance(30 * time.Millisecond)
		if len(fake.focusCalls) != before {
			t.Fatalf("focus fired while pinned: %v", fake.focusCalls)
		}
		tt.KeyRelease(0, ui.Key2)
		if err := st.changeCaster("id-b", func(c *config.Caster) { c.Pinned = false }); err != nil {
			t.Fatal(err)
		}
		tt.Advance(30 * time.Millisecond)

		// Losing live picture releases.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() == "" {
			t.Fatal("focus not held before losing live picture")
		}
		st.hasPicture.Set(false)
		tt.Advance(50 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("non-live left TempFocus %q", st.TempFocus.Peek())
		}
		st.hasPicture.Set(true)
		tt.KeyRelease(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)

		// Leaving the stage releases via setPage and unmount cleanup.
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() == "" {
			t.Fatal("focus not held before leaving stage")
		}
		st.setPage(Home)
		tt.Advance(50 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("leaving stage left TempFocus %q", st.TempFocus.Peek())
		}
		tt.KeyRelease(0, ui.Key1)

		// Entering fullscreen releases too.
		if st.Page.Peek() != Home {
			t.Fatal("expected to still be on Home before returning")
		}
		st.setPage(Stage)
		tt.Advance(100 * time.Millisecond)
		tt.KeyPress(0, ui.Key2)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "id-b" {
			t.Fatalf("focus before fullscreen = %q", st.TempFocus.Peek())
		}
		st.fullscreen(true)
		tt.Advance(100 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("fullscreen left TempFocus %q", st.TempFocus.Peek())
		}
		st.fullscreen(false)
		tt.KeyRelease(0, ui.Key2)
		tt.Advance(50 * time.Millisecond)
		assertNoUntracked(t, tt)
	})

	t.Run("text focus", func(t *testing.T) {
		st, tt, _ := mountLiveStage(t, 1280, 800, false, casters()...)
		defer tt.Close()
		fake := &fakeReplay{}
		hookReplay(t, st, fake, nil)

		st.setDock(true, true)
		tt.Advance(200 * time.Millisecond)
		click(t, tt, "添加链接")
		tt.Advance(100 * time.Millisecond)
		if !tt.Focused("直播间链接") {
			t.Fatalf("input not focused: %v", tt.Texts())
		}
		tt.KeyPress(0, ui.Key1)
		tt.Advance(50 * time.Millisecond)
		if len(fake.focusCalls) != 0 || st.TempFocus.Peek() != "" {
			t.Fatalf("focus triggered while text focused: calls=%v temp=%q", fake.focusCalls, st.TempFocus.Peek())
		}
		tt.KeyRelease(0, ui.Key1)

		// Releasing when focus moves into text while a key is already held.
		if err := tt.Focus("高能与回看"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(50 * time.Millisecond)
		tt.KeyPress(0, ui.Key1)
		tt.Advance(30 * time.Millisecond)
		if st.TempFocus.Peek() != "id-a" {
			t.Fatalf("focus not held: %q", st.TempFocus.Peek())
		}
		if err := tt.Focus("直播间链接"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(350 * time.Millisecond)
		if st.TempFocus.Peek() != "" {
			t.Fatalf("text focus did not release TempFocus: %q", st.TempFocus.Peek())
		}
		tt.KeyRelease(0, ui.Key1)
		assertNoUntracked(t, tt)
	})

	t.Run("official only single source", func(t *testing.T) {
		official := testCaster("id-official", "官方")
		official.IsOfficial = true
		ws := config.Default()
		ws.Casters = []config.Caster{official}
		st := NewState(theme.DefaultSettings(), ws)
		st.ViewportWidth.Set(1280)
		st.ViewportHeight.Set(800)
		tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
		defer tt.Close()
		st.setPage(Stage)
		makeLive(t, st, "id-official")
		tt.Advance(time.Second)
		fake := &fakeReplay{}
		hookReplay(t, st, fake, nil)
		tt.KeyPress(0, ui.Key1)
		tt.Advance(50 * time.Millisecond)
		if len(fake.focusCalls) != 0 || st.TempFocus.Peek() != "" {
			t.Fatalf("official-only stage focused: calls=%v temp=%q", fake.focusCalls, st.TempFocus.Peek())
		}
		tt.KeyRelease(0, ui.Key1)
	})
}

func TestStageSteerNoTabCapture(t *testing.T) {
	st, tt, ctx := mountLiveStage(t, 1280, 800, false, stageCastors()...)
	defer tt.Close()
	fake := &fakeReplay{skipAck: live.SkipAck{Accepted: true}}
	hookReplay(t, st, fake, nil)

	focusedButton := func() string {
		for _, node := range tt.AccessAll() {
			if node.Role == ui.RoleButton && node.Name != "" && tt.Focused(node.Name) {
				return node.Name
			}
		}
		return ""
	}
	before := focusedButton()
	tt.Key(0, ui.KeyTab)
	if fake.skipCalls != 0 || st.SteerHint.Peek() != "" {
		t.Fatalf("Tab triggered steering: skips=%d hint=%q", fake.skipCalls, st.SteerHint.Peek())
	}
	first := focusedButton()
	if first == "" || first == before {
		t.Fatalf("Tab did not move focus: before=%q after=%q", before, first)
	}
	tt.Key(0, ui.KeyTab)
	second := focusedButton()
	if second == "" || second == first {
		t.Fatalf("second Tab did not move focus: first=%q second=%q", first, second)
	}

	// Tab still enters an open popover panel.
	click(t, tt, "高能与回看")
	tt.Advance(100 * time.Millisecond)
	entered := false
	for range 4 {
		tt.Key(0, ui.KeyTab)
		if ui.Untrack(ctx.FocusInOverlay) {
			entered = true
			break
		}
	}
	if !entered {
		t.Fatalf("Tab did not enter the popover panel; focused=%q", focusedButton())
	}
	if fake.skipCalls != 0 {
		t.Fatalf("Tab in popover triggered steering: %d", fake.skipCalls)
	}
	assertNoUntracked(t, tt)
}
