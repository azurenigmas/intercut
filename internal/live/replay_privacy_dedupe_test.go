package live

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/ingest"
)

func TestHighlightSummarySanitizerRejectsLinksAccountsAndCredentials(t *testing.T) {
	forbidden := []string{
		"访问示例.中国",
		"帳號abc密碼xyz",
		"郵件地址abc",
		"账 号 １２３４５",
		"访问 ｅｘａｍｐｌｅ．ｃｏｍ",
		"拨打 123 456 7890",
		"账号123456，密码654321，访问 example.com",
		"账号 123456",
		"我的帐号是abc",
		"密码 abc",
		"password reset",
		"/example.com/",
		"passwd=123",
		"pwd: hunter2",
		"token abc",
		"cookie value",
		"bearer xyz",
		"secret abc",
		"credential abc",
		"authorization abc",
		"api_key abc",
		"access_key abc",
		"username abc",
		"user id abc",
		"account abc",
		"login now",
		"sign in",
		"wxid_abc",
		"验证码 889900",
		"手机号13800138000",
		"身份证 1234",
		"银行卡 6222",
		"微信 abc",
		"邮箱 abc",
		"网址 abc",
		"链接 abc",
		"登录 abc",
		"密钥 abc",
		"凭证 abc",
		"授权码 abc",
		"访问 example.com",
		"see www.example.invalid",
		"open http://x",
		"mail a@b.com",
		"fullwidth ＠handle",
		"template {{value}}",
		"env ${HOME}",
		"mailto:someone",
		"abc123456",
		"call 13800138000",
		"bad\u200bzero-width",
		"line\x07bell",
		"《标题》",
	}
	for _, text := range forbidden {
		if got := sanitizeHighlightText(text); got != "" {
			t.Errorf("sanitizeHighlightText(%q) = %q, want empty", text, got)
		}
	}
	allowed := []string{
		"这一波直接团灭对面五个人",
		"下路趁机带兵线推高地",
		"这波打得对面完全没脾气",
		"3比2",
		"5个人",
		"我们拿下了风暴龙王",
		"这一波 直接团灭",
	}
	for _, text := range allowed {
		if got := sanitizeHighlightText(text); got != text {
			t.Errorf("sanitizeHighlightText(%q) = %q, want preserved", text, got)
		}
	}
	long := strings.Repeat("龙", 60)
	if got := sanitizeHighlightText(long); len([]rune(got)) != 48 {
		t.Errorf("long summary length = %d, want 48", len([]rune(got)))
	}
}

func TestHighlightIncludeTextNeverLeaksAccountsOrLinks(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	sensitive := "这一波直接团灭对面五个人 账号123456，密码654321，访问 example.com"
	sentinels := []string{"123456", "PASSWORD", "mxauuxlj", "example.com", "密码", "账号", "访问 "}
	p := newCertifiedRealProgramme(t, ffmpeg)
	s := p.session
	var logBuf bytes.Buffer
	s.opts.HighlightLog = &logBuf
	s.opts.HighlightIncludeText = true
	s.hl = newHighlightState(s, true, true)
	a := s.sources["a"]
	officialEnergyBands(s.sources["ref"], 0, 70000, [][2]int64{{28000, 34000}})
	setSpeech(a, segOf("a", 30000, 33000, sensitive, 1.2))
	playBlocks(p, a, 17000, 17000, 19000)
	vis := &slot{source: a, track: a.track.Load()}
	h := s.replay
	for at := int64(0); at < 40*48000; at += 4800 {
		h.addVisual(at, visual{main: vis, mediaOffset: 0})
	}
	h.addVisual(40*48000, visual{main: vis, mediaOffset: 0})
	addProgrammePCM(h, 0, 40*48000)
	setHeard(s, 36000*48)
	s.emitHighlightProtocol()
	p.settle(true)
	s.emitHighlightSummary()
	_ = s.closeHighlightLog()
	events := s.Highlights()
	if len(events) != 1 {
		t.Fatalf("certified events = %+v", events)
	}
	if events[0].Text != "" {
		t.Fatalf("event leaked summary: %q", events[0].Text)
	}
	logText := logBuf.String()
	if !strings.Contains(logText, "\"event\":\"highlight\"") {
		t.Fatalf("missing highlight record in log: %s", logText)
	}
	for _, bad := range append(sentinels, "\"text\"") {
		if strings.Contains(logText, bad) {
			t.Fatalf("explicit log leaked %q: %s", bad, logText)
		}
	}
	// The same certified event exported with include-text must not carry the
	// unsafe summary into timeline.json or premiere.xml.
	out := filepath.Join(t.TempDir(), "privacy")
	if _, err := s.ExportLatestHighlight(t.Context(), out); err != nil {
		t.Fatalf("export failed: %v", err)
	}
	timeline, err := os.ReadFile(filepath.Join(out, "timeline.json"))
	if err != nil {
		t.Fatal(err)
	}
	xmlData, err := os.ReadFile(filepath.Join(out, "premiere.xml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range append(sentinels, "\"text\"", "团灭") {
		if strings.Contains(string(timeline), bad) {
			t.Fatalf("timeline leaked %q: %s", bad, timeline)
		}
		if strings.Contains(string(xmlData), bad) {
			t.Fatalf("XML leaked %q: %s", bad, xmlData)
		}
	}
}

func TestHighlightContentDedupeSkipsUnusableNewerInstance(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	const content = "shared-native-sentence"
	setup := func(t *testing.T, mode string) (*Session, uint64, uint64) {
		t.Helper()
		f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
		s := f.session
		h := s.replay
		switch mode {
		case "picture":
			// Newer instance has audio but no retained picture.
			addVisibleRange(h, f.slot, 0, 2*48000)
			addProgrammePCM(h, 0, 3*48000)
		case "audio":
			// Newer instance has picture but no retained PCM.
			addVisibleRange(h, f.slot, 0, 3*48000)
			addProgrammePCM(h, 0, 2*48000)
		default:
			addVisibleRange(h, f.slot, 0, 3*48000)
			addProgrammePCM(h, 0, 3*48000)
		}
		f.markHeard(3 * 48000)
		q := f.source.admission.Load().qual
		switch mode {
		case "picture":
			installCertifiedAudioSpan(s, q, 1, 1, 0, 2*48000)
			installCertifiedAudioSpan(s, q, 1, 2, 2*48000, 3*48000)
		case "audio":
			installCertifiedAudioSpan(s, q, 1, 1, 0, 2*48000)
			installCertifiedAudioSpan(s, q, 1, 2, 2*48000, 3*48000)
		default:
			installCertifiedAudioSpan(s, q, 1, 1, 0, 3*48000)
			installCertifiedAudioSpan(s, q, 1, 2, 0, 3*48000)
		}
		olderID := submitCertifiedCandidate(t, s, q, highlightPayload{
			kind: HighlightClimax, score: 0.81, peak: 48000,
			coreStart: 38400, coreEnd: 57600, start: 0, end: 3 * 48000,
			epoch: 1, continuity: 1, ident: "older-instance", content: content,
		})
		newerID := submitCertifiedCandidate(t, s, q, highlightPayload{
			kind: HighlightClimax, score: 0.81, peak: 120000,
			coreStart: 110000, coreEnd: 130000, start: 0, end: 3 * 48000,
			epoch: 1, continuity: 2, ident: "newer-instance", content: content,
		})
		return s, olderID, newerID
	}
	for _, tc := range []struct {
		mode   string
		reason string
	}{
		{"picture", "picture-not-retained"},
		{"audio", "audio-not-retained"},
	} {
		t.Run("newer-missing-"+tc.mode, func(t *testing.T) {
			s, olderID, newerID := setup(t, tc.mode)
			events := s.Highlights()
			if len(events) != 2 {
				t.Fatalf("events = %+v", events)
			}
			var older, newer HighlightEvent
			for _, ev := range events {
				switch ev.ID {
				case olderID:
					older = ev
				case newerID:
					newer = ev
				}
			}
			if !older.Exportable || older.UnavailableReason != "" {
				t.Fatalf("older usable instance was suppressed: %+v", older)
			}
			if newer.Exportable || newer.UnavailableReason != tc.reason {
				t.Fatalf("newer unavailable reason = %q, want %q (%+v)", newer.UnavailableReason, tc.reason, newer)
			}
			if !s.authorizeHighlight(olderID, older.Revision) {
				t.Fatalf("older usable instance was not authorized: %+v", older)
			}
			out := filepath.Join(t.TempDir(), "older")
			result, err := s.ExportLatestHighlight(t.Context(), out)
			if err != nil {
				t.Fatalf("export of older instance failed: %v", err)
			}
			if result.ID != olderID || result.Kind != HighlightClimax || result.Frames != 60 {
				t.Fatalf("exported wrong instance: %+v older=%d newer=%d", result, olderID, newerID)
			}
			for _, entry := range []string{"programme.mp4", "programme.wav", "timeline.json", "premiere.xml"} {
				if _, err := os.Stat(filepath.Join(out, entry)); err != nil {
					t.Fatalf("missing %s: %v", entry, err)
				}
			}
			if _, err := os.Stat(out + ".zip"); err != nil {
				t.Fatalf("missing ZIP: %v", err)
			}
			var afterOlder, afterNewer HighlightEvent
			for _, ev := range s.Highlights() {
				switch ev.ID {
				case olderID:
					afterOlder = ev
				case newerID:
					afterNewer = ev
				}
			}
			if !afterOlder.Exported {
				t.Fatalf("older instance not marked exported: %+v", afterOlder)
			}
			if afterNewer.Exported {
				t.Fatalf("newer unavailable instance was marked exported: %+v", afterNewer)
			}
		})
	}
	t.Run("both-usable-newest-wins", func(t *testing.T) {
		s, olderID, newerID := setup(t, "both")
		events := s.Highlights()
		if len(events) != 2 {
			t.Fatalf("events = %+v", events)
		}
		var older, newer HighlightEvent
		for _, ev := range events {
			switch ev.ID {
			case olderID:
				older = ev
			case newerID:
				newer = ev
			}
		}
		if older.Exportable || older.UnavailableReason != "duplicate-content" {
			t.Fatalf("older usable duplicate should be suppressed: %+v", older)
		}
		if !newer.Exportable {
			t.Fatalf("newer usable instance should be exportable: %+v", newer)
		}
		if s.authorizeHighlight(olderID, older.Revision) {
			t.Fatal("older duplicate should not be authorized while newer is usable")
		}
		out := filepath.Join(t.TempDir(), "newer")
		result, err := s.ExportLatestHighlight(t.Context(), out)
		if err != nil {
			t.Fatalf("export of newer instance failed: %v", err)
		}
		if result.ID != newerID {
			t.Fatalf("exported %d, want newer %d", result.ID, newerID)
		}
	})
	_ = errors.Is
	_ = time.Second
}

// #10 second scenario: the newer playback still has retained picture mapping
// and programme PCM (so the cheap precheck accepts it), but its TS ring
// snapshot was evicted. Export must fall through to the older same-content
// instance and authorization must accept it because the newer one is known
// unusable; successful export keeps content dedupe.
func TestHighlightContentDedupeFallsBackWhenNewerTSEvicted(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	s := f.session
	h := s.replay
	// Newer interval [2s,3s) maps to a qualified source whose ring has no
	// TS GOPs at all, so only the snapshot step can detect the eviction.
	badLane := &lane{epoch: 55}
	badQ := &qualification{caster: "caster-evicted", label: "cev"}
	badQ.alive.Store(true)
	badPermit := &admission{lane: badLane, qual: badQ}
	badSrc := &source{profile: config.Caster{ID: "caster-evicted"}, ring: ingest.NewRing(120*time.Second, 4096)}
	badSrc.admission.Store(badPermit)
	badTrack := &tracking{lane: badLane, permit: badPermit, version: 1, offset: f.track.offset}
	badSlot := &slot{source: badSrc, track: badTrack}
	for at := int64(0); at < 2*48000; at += 4800 {
		h.addVisual(at, visual{main: f.slot, mediaOffset: 0})
	}
	for at := int64(2 * 48000); at < 3*48000; at += 4800 {
		h.addVisual(at, visual{main: badSlot, mediaOffset: 0})
	}
	h.addVisual(3*48000, visual{main: badSlot, mediaOffset: 0})
	addProgrammePCM(h, 0, 3*48000)
	f.markHeard(3 * 48000)
	q := f.source.admission.Load().qual
	// Both continuity segments have valid audio qualification; the newer
	// instance passes exportPrecheck completely.
	installCertifiedAudioSpan(s, q, 1, 1, 0, 2*48000)
	installCertifiedAudioSpan(s, q, 1, 2, 2*48000, 3*48000)
	const content = "shared-evicted-sentence"
	olderID := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.81, peak: 48000,
		coreStart: 38400, coreEnd: 57600, start: 0, end: 3 * 48000,
		epoch: 1, continuity: 1, ident: "older-ev", content: content,
	})
	newerID := submitCertifiedCandidate(t, s, q, highlightPayload{
		kind: HighlightClimax, score: 0.81, peak: 120000,
		coreStart: 110000, coreEnd: 130000, start: 0, end: 3 * 48000,
		epoch: 1, continuity: 2, ident: "newer-ev", content: content,
	})
	events := s.Highlights()
	if len(events) != 2 {
		t.Fatalf("events = %+v", events)
	}
	var older, newer HighlightEvent
	for _, ev := range events {
		switch ev.ID {
		case olderID:
			older = ev
		case newerID:
			newer = ev
		}
	}
	// Precheck cannot see the evicted TS ring: newer looks usable and older
	// is only marked duplicate-content, not unavailable for media reasons.
	if !newer.Exportable || newer.UnavailableReason != "" {
		t.Fatalf("newer should pass precheck before snapshot: %+v", newer)
	}
	if older.Exportable || older.UnavailableReason != "duplicate-content" {
		t.Fatalf("older should be precheck duplicate before fallback: %+v", older)
	}
	out := filepath.Join(t.TempDir(), "ts-evicted")
	result, err := s.ExportLatestHighlight(t.Context(), out)
	if err != nil {
		t.Fatalf("export did not fall back to older instance: %v", err)
	}
	if result.ID != olderID || result.Frames != 60 {
		t.Fatalf("exported %+v, want older %d", result, olderID)
	}
	for _, entry := range []string{"programme.mp4", "programme.wav", "timeline.json", "premiere.xml"} {
		if _, err := os.Stat(filepath.Join(out, entry)); err != nil {
			t.Fatalf("missing %s: %v", entry, err)
		}
	}
	if _, err := os.Stat(out + ".zip"); err != nil {
		t.Fatalf("missing ZIP: %v", err)
	}
	var afterOlder, afterNewer HighlightEvent
	for _, ev := range s.Highlights() {
		switch ev.ID {
		case olderID:
			afterOlder = ev
		case newerID:
			afterNewer = ev
		}
	}
	if !afterOlder.Exported {
		t.Fatalf("older instance not marked exported: %+v", afterOlder)
	}
	if afterNewer.Exported || afterNewer.Exportable || afterNewer.UnavailableReason != "already-exported" {
		t.Fatalf("successful export must keep content dedupe: %+v", afterNewer)
	}
	// A second export must not offer the same content again.
	if _, err := s.ExportLatestHighlight(t.Context(), filepath.Join(t.TempDir(), "again")); !errors.Is(err, ErrHighlightUnavailable) {
		t.Fatalf("second export err = %v, want ErrHighlightUnavailable", err)
	}
}
