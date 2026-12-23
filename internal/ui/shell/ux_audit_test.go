package shell

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/content"
	"github.com/azurenigmas/intercut/internal/live"
	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestConnectionStageLabelsCancelAndRetry(t *testing.T) {
	ws := config.Default()
	const id = "bilibili:21144080"
	ws.Casters = []config.Caster{{ID: id, Name: "B站赛事", Platform: platform.Bilibili, RoomID: "21144080", URL: "https://live.bilibili.com/21144080", Enabled: true}}
	st := NewState(theme.DefaultSettings(), ws)
	retried := 0
	st.Refresh = func() { retried++ }
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()

	st.setPage(Stage)
	tt.Advance(400 * time.Millisecond)

	for _, tc := range []struct {
		stage live.ConnectStage
		want  string
	}{
		{live.StageResolving, "正在解析直播间地址"},
		{live.StageCapturing, "正在连接视频流"},
		{live.StageBuffering, "正在缓冲首帧"},
		{live.StageProbing, "正在核验画面内容"},
	} {
		st.Status.Set([]live.Status{{ID: id, Stage: tc.stage, StageSinceMS: time.Now().Add(-3 * time.Second).UnixMilli()}})
		tt.Advance(200 * time.Millisecond)
		if !tt.HasText(tc.want) {
			t.Fatalf("stage %v missing %q in %q", tc.stage, tc.want, tt.Texts())
		}
		if !tt.HasText("取消") {
			t.Fatalf("missing cancel button during %v: %q", tc.stage, tt.Texts())
		}
	}

	// Failure state shows retry and expandable detail even with diagnostics off.
	st.Status.Set([]live.Status{{ID: id, Lost: true, Stage: live.StageFailed, Detail: "capture: HTTP 403"}})
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("信号中断") || !tt.HasText("重试") || !tt.HasText("查看详情") || tt.HasText("capture: HTTP 403") {
		t.Fatalf("unexpected failed state UI: %q", tt.Texts())
	}
	click(t, tt, "连接详情")
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("capture: HTTP 403") || !tt.HasText("收起详情") {
		t.Fatalf("failed detail did not expand: %q", tt.Texts())
	}
	click(t, tt, "重试")
	tt.Advance(100 * time.Millisecond)
	if retried != 1 {
		t.Fatalf("retry callback count = %d, want 1", retried)
	}

	// Cancel on a single source removes it cleanly and returns to standby.
	st.Status.Set([]live.Status{{ID: id, Stage: live.StageResolving}})
	tt.Advance(200 * time.Millisecond)
	click(t, tt, "取消连接")
	tt.Advance(300 * time.Millisecond)
	if len(st.Workspace.Peek().Casters) != 0 {
		t.Fatalf("cancel did not remove single source: %+v", st.Workspace.Peek().Casters)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestDegradedStatusAndEmptyGroupSignposting(t *testing.T) {
	roster, err := bundledRoster()
	if err != nil {
		t.Fatal(err)
	}
	ws := config.Default()
	ws.Casters = []config.Caster{{ID: "huya:660002", Name: "虎牙赛事", Platform: platform.Huya, RoomID: "660002", URL: "https://www.huya.com/660002", Enabled: true}}
	st := NewState(theme.DefaultSettings(), ws)
	st.SetRoster(roster)
	st.SilentMode = true
	tt := ui.NewTesterWith(func() { View(st) }, 1280, 800, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()

	st.setPage(Stage)
	st.Status.Set([]live.Status{{ID: "huya:660002", Bytes: 1024, Tracking: align.StateDegraded}})
	st.InspectorOpen.Set(true)
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText("同步降级") || tt.HasText("已断开") {
		t.Fatalf("StateDegraded should show 同步降级 instead of 已断开: %q", tt.Texts())
	}

	// Empty groups tab uses clearer action copy and lands on system library with guidance.
	click(t, tt, "主播组")
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("去选主播建组") {
		t.Fatalf("missing updated empty-group CTA: %q", tt.Texts())
	}
	click(t, tt, "去选主播建组")
	tt.Advance(500 * time.Millisecond)
	if st.Page.Peek() != Preferences || !tt.HasText("勾选左侧方框选择主播，即可新建主播组") {
		t.Fatalf("empty-group CTA did not guide to selection: page=%v texts=%q", st.Page.Peek(), tt.Texts())
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
}

func TestNonMatchDelayTargetExplanation(t *testing.T) {
	ws := config.Default()
	ws.Settings.BufferSeconds = 60
	ws.Casters = []config.Caster{
		{ID: "huya:660002", Name: "王者荣耀赛事", Platform: platform.Huya, RoomID: "660002", URL: "https://www.huya.com/660002", Enabled: true},
		{ID: "bilibili:21144080", Name: "哔哩哔哩王者荣耀赛事", Platform: platform.Bilibili, RoomID: "21144080", URL: "https://live.bilibili.com/21144080", Enabled: true},
	}
	st := NewState(theme.DefaultSettings(), ws)
	st.Status.Set([]live.Status{{ID: "huya:660002", Content: content.NonMatch, Bytes: 512}})
	st.Monitor.Set(live.ProgramMonitor{Direct: true})
	if !st.nonMatchOnly() || appliedSeconds(st) != 0 || st.DelaySeconds() != 60 {
		t.Fatalf("unexpected non-match state: nonMatch=%v applied=%d target=%d", st.nonMatchOnly(), appliedSeconds(st), st.DelaySeconds())
	}
	tt := ui.NewTesterWith(func() { stageDelaySelector(st, st.StageTheme) }, 380, 120, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Advance(200 * time.Millisecond)
	if !tt.HasText("当前实时 · 目标 60 秒") {
		t.Fatalf("missing non-match delay explanation: %q", tt.Texts())
	}
}
