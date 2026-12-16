package shell

import (
	"fmt"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func standbyTester(w, h int, reduce bool) (*State, *ui.Tester) {
	st := NewState(theme.DefaultSettings(), config.Default())
	st.ViewportWidth.Set(w)
	st.ViewportHeight.Set(h)
	tt := ui.NewTesterWith(func() { View(st) }, float32(w), float32(h), ui.TesterOptions{ReduceMotion: reduce})
	st.setPage(Stage)
	tt.Advance(time.Second)
	return st, tt
}

var previewDir, _ = filepath.Abs("../../../build")

func standbyPreview(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if os.Getenv("INTERCUT_PREVIEW") != "1" {
		return
	}
	f, err := os.Create(filepath.Join(previewDir, "standby-"+name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestStandbyLayout(t *testing.T) {
	for _, wh := range [][2]int{{640, 500}, {1280, 720}, {1920, 1080}} {
		w, h := wh[0], wh[1]
		t.Run(fmt.Sprint(w), func(t *testing.T) {
			st, tt := standbyTester(w, h, w != 1280)
			for _, sz := range fontSizeTiers {
				st.Theme.SetUIFontSize(sz)
				tt.Advance(time.Second)
				r, ok := tt.Find("粘贴剪贴板链接")
				if !ok || math.Abs(float64(r.Center().X)-float64(w)/2) > 1 || r.Y < float32(h)/2-24 || !tt.HasText("Ctrl") || !tt.HasText("V") || tt.HasText("待机中") {
					t.Fatal(r, tt.Texts())
				}
				if sz == 14 {
					standbyPreview(t, tt, fmt.Sprint(w))
				}
				click(t, tt, "展开导播舱")
				tt.Advance(time.Second)
				if !tt.HasText("待机中") || tt.HasText("拖入直播间链接") {
					t.Fatal(tt.Texts())
				}
				if sz == 14 {
					standbyPreview(t, tt, fmt.Sprint(w)+"-dock")
				}
				click(t, tt, "添加链接")
				tt.Advance(time.Second)
				if !tt.Focused("直播间链接") {
					t.Fatal("input did not receive focus")
				}
				tt.SetClipboard("https://www.huya.com/660000")
				tt.Key(ui.Cmd, ui.KeyV)
				tt.Frame()
				if st.linkInput.Peek() == "" || st.linkPending || len(st.Workspace.Peek().Casters) > 0 {
					t.Fatal("field paste intercepted")
				}
				st.linkInput.Set("")
				click(t, tt, "收起导播舱")
				tt.Advance(time.Second)
			}
			if u := tt.Untracked(); len(u) != 0 {
				t.Fatal(u)
			}
		})
	}
}

func TestStandbyOfferPlacement(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	st.ClipboardText("https://live.douyin.com/80017709309")
	tt.Advance(time.Second)
	standbyPreview(t, tt, "offer")
	action, ok := tt.Find("一键导入")
	if !ok || action.Y < 250 || action.Y > 310 || tt.HasText("粘贴剪贴板链接") {
		t.Fatal(action, tt.Texts())
	}
	tt.Advance(time.Second)
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	action, ok = tt.Find("一键导入")
	if !ok || action.Y > 100 {
		t.Fatal(action)
	}
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" {
		t.Fatal("moving the card restarted timeout")
	}
	click(t, tt, "收起导播舱")
	tt.Advance(time.Second)
	st.ClipboardText("https://www.douyu.com/99999")
	tt.Advance(time.Second)
	if err := tt.Focus("一键导入"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(9 * time.Second)
	if st.offer.Peek().key == "" {
		t.Fatal("focus did not pause")
	}
	st.ClipboardText("plain text")
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" || !tt.HasText("粘贴剪贴板链接") {
		t.Fatal(tt.Texts())
	}
}

func TestStandbyManualPaste(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	st.ClipboardWatch.Set(false)
	tt.Frame()
	paste := func(raw string, button bool, want int) {
		tt.SetClipboard(raw)
		if button {
			click(t, tt, "粘贴剪贴板链接")
		} else {
			tt.Key(ui.Cmd, ui.KeyV)
		}
		for until := time.Now().Add(2 * time.Second); st.linkPending && time.Now().Before(until); {
			tt.Frame()
			time.Sleep(time.Millisecond)
		}
		tt.Advance(time.Second)
		if st.linkPending || len(st.Workspace.Peek().Casters) != want {
			t.Fatal(raw, tt.Texts())
		}
	}
	paste("invalid", true, 0)
	if !tt.HasText(unsupportedInput) {
		t.Fatal(tt.Texts())
	}
	paste("https://www.huya.com/660000", true, 1)
	if err := st.removeCaster(st.Workspace.Peek().Casters[0].ID); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	paste("https://www.huya.com/660000 https://www.huya.com/660000 https://live.bilibili.com/6 https://www.douyu.com/99999 https://live.douyin.com/80017709309", false, 4)
}

func TestStandbyDragAndDelay(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	frame := standbyFrame(ui.Rect{W: 640, H: 500})
	sample := func() int {
		img := tt.Image()
		maxInk := 0
		for x := int(frame.X); x < int(frame.X)+12; x++ {
			for y := int(frame.Y); y < int(frame.Y)+3; y++ {
				maxInk = max(maxInk, int(img.RGBAAt(x, y).R))
			}
		}
		return maxInk
	}
	before := sample()
	if !tt.DragData(ui.Point{X: 320, Y: 250}, transfer.TextData("https://live.bilibili.com/6"), transfer.Copy) {
		t.Fatal("drop rejected")
	}
	tt.Advance(time.Second)
	if !st.dragOver.Peek() || sample() <= before {
		t.Fatal("frame did not brighten", before, sample())
	}
	tt.DragDataOut()
	tt.Advance(time.Second)
	if st.dragOver.Peek() || sample() != before {
		t.Fatal("drag highlight left behind")
	}
	r, _ := tt.Find("播放延迟")
	pixel := func() uint8 { return tt.Image().RGBAAt(int(r.Center().X), int(r.Y)+5).R }
	idle := pixel()
	if err := tt.Hover("播放延迟"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if pixel() != idle || st.DelayOpen.Peek() {
		t.Fatal("disabled delay responded to hover")
	}
}

func TestStandbyOfferPageAndClipboardChange(t *testing.T) {
	st, tt := standbyTester(1280, 720, true)
	st.ClipboardText("https://www.huya.com/660000")
	tt.Advance(2 * time.Second)
	st.setPage(Preferences)
	tt.Advance(time.Second)
	r, ok := tt.Find("一键导入")
	if !ok || r.Y > 100 {
		t.Fatal(r, tt.Texts())
	}
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" {
		t.Fatal("preference page restarted timeout")
	}
	st.setPage(Stage)
	st.ScanClipboard = func() {}
	st.ClipboardText("https://www.douyu.com/99999")
	tt.Advance(time.Second)
	tt.SetClipboard("https://live.bilibili.com/6")
	click(t, tt, "一键导入")
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) > 0 || st.offer.Peek().key != "bilibili:6" {
		t.Fatal("committed stale offer", tt.Texts())
	}
	st.ClipboardWatch.Set(false)
	tt.Advance(time.Second)
	if st.offer.Peek().key != "" || !tt.HasText("粘贴剪贴板链接") {
		t.Fatal(tt.Texts())
	}
}

func TestStandbyLibraryPrecedesGroup(t *testing.T) {
	st, tt := standbyTester(640, 500, true)
	st.ClipboardText("https://www.huya.com/660000")
	tt.Advance(time.Second)
	click(t, tt, "一键导入")
	id := st.Workspace.Peek().Casters[0].ID
	if err := st.putGroup(config.Group{ID: "kpl", Name: "KPL", Members: []string{"huya:660000"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.removeCaster(id); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	click(t, tt, "展开导播舱")
	tt.Advance(time.Second)
	if _, ok := tt.Find("本场 虎牙 660000"); !ok {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "主播组")
	tt.Advance(time.Second)
	if !tt.HasText("KPL") || tt.HasText("虎牙 660000") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "KPL")
	tt.Advance(time.Second)
	if len(st.Workspace.Peek().Casters) != 1 || tt.HasText("接入直播间") {
		t.Fatal(tt.Texts())
	}
	if err := st.changeCaster(id, func(c *config.Caster) { c.Muted = true }); err != nil {
		t.Fatal(err)
	}
	tt.Advance(time.Second)
	if tt.HasText("接入直播间") || !tt.HasText("本场主播") {
		t.Fatal(tt.Texts())
	}
}

func TestExitStageNoSignalLostFlash(t *testing.T) {
	for _, withDock := range []bool{false, true} {
		name := "dock-closed"
		if withDock {
			name = "dock-open"
		}
		t.Run(name, func(t *testing.T) {
			st, tt := standbyTester(1280, 720, false)
			if withDock {
				click(t, tt, "展开导播舱")
				tt.Advance(time.Second)
				if !tt.HasText("待机中") {
					t.Fatalf("standby mark missing with dock open: %q", tt.Texts())
				}
			}
			click(t, tt, "返回首页")
			for step := range 32 {
				tt.Advance(20 * time.Millisecond)
				if tt.HasText("信号中断") {
					t.Fatalf("exit flashed 信号中断 at step %d: %q", step, tt.Texts())
				}
			}
			if st.Page.Peek() != Home {
				t.Fatalf("did not return to Home: %v", st.Page.Peek())
			}
			if !withDock {
				click(t, tt, welcomeAction)
				tt.Advance(96 * time.Millisecond)
				standbyPreview(t, tt, "stage-enter-mid")
				tt.Advance(time.Second)
			}
			if u := tt.Untracked(); len(u) > 0 {
				t.Fatal(u)
			}
		})
	}
}
