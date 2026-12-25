package live

import (
	"os/exec"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
)

func TestChatScorePeaksIsolateTrackingVersion(t *testing.T) {
	var r chatRadar
	qa, qb := testQual(21, "a", "huya:1"), testQual(22, "b", "douyu:2")
	add := func(q *qualification, version uint64, prefix string, from, to, per int) {
		t.Helper()
		for i := from; i <= to; i++ {
			for k := 0; k < per; k++ {
				if !r.addQualifiedMessage(q, version, prefix+itoa(i)+"-"+itoa(k), int64(i)*2000) {
					t.Fatalf("message rejected: %s %d %d", prefix, i, k)
				}
			}
		}
	}
	// Establish baselines and a version-1 cross-room burst.
	add(qa, 1, "a", 0, 11, 3)
	add(qb, 1, "b", 0, 11, 3)
	add(qa, 1, "a", 20, 21, 8)
	add(qb, 1, "b", 20, 21, 8)
	active1 := map[*qualification]uint64{qa: 1, qb: 1}
	peaks, _ := r.scorePeaksVersioned(23, active1, true)
	if len(peaks) != 1 || peaks[0].messages != 32 || peaks[0].timelineMS != 42000 {
		t.Fatalf("version 1 peak missing: %+v", peaks)
	}

	// A relock bumps the tracking version while the admission token survives.
	// The old peak must disappear even before any new message arrives.
	active2 := map[*qualification]uint64{qa: 2, qb: 2}
	if peaks, _ := r.scorePeaksVersioned(23, active2, true); len(peaks) != 0 {
		t.Fatalf("old tracking version peak survived relock: %+v", peaks)
	}

	// New-version messages must reach the threshold on their own; one each
	// cannot combine with the purged version-1 burst.
	if !r.addQualifiedMessage(qa, 2, "a2-0", 20*2000) || !r.addQualifiedMessage(qb, 2, "b2-0", 20*2000) {
		t.Fatal("version 2 messages rejected")
	}
	if peaks, _ := r.scorePeaksVersioned(23, active2, true); len(peaks) != 0 {
		t.Fatalf("old and new versions combined to reach the threshold: %+v", peaks)
	}
	for k := 1; k < 3; k++ {
		if !r.addQualifiedMessage(qa, 2, "a2-"+itoa(k), 20*2000) || !r.addQualifiedMessage(qb, 2, "b2-"+itoa(k), 20*2000) {
			t.Fatal("version 2 message rejected")
		}
	}
	peaks, _ = r.scorePeaksVersioned(23, active2, true)
	if len(peaks) != 1 || peaks[0].messages != 6 {
		t.Fatalf("version 2 peak wrong (old counts leaked): %+v", peaks)
	}
}

func TestChatScoringRejectsEmptyMessageIDs(t *testing.T) {
	var r chatRadar
	qa, qb := testQual(31, "a", "huya:1"), testQual(32, "b", "douyu:2")
	for i := 0; i < 20; i++ {
		if r.addQualifiedMessage(qa, 1, "", int64(i)*2000) || r.addQualifiedMessage(qb, 1, "", int64(i)*2000) {
			t.Fatal("empty message ID entered scoring statistics")
		}
	}
	active := map[*qualification]uint64{qa: 1, qb: 1}
	if peaks, _ := r.scorePeaksVersioned(23, active, true); len(peaks) != 0 {
		t.Fatalf("empty IDs formed a peak: %+v", peaks)
	}
}

func TestAddChatEmptyIDDoesNotScoreAndVersionBumpPurges(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg not found")
	}
	f := newReplayTestFixture(t, ffmpeg, 10, 30, 90, 3)
	f.session.start = time.Now()
	permit := f.source.admission.Load()
	q := permit.qual
	tr := &tracking{lane: f.track.lane, permit: permit, version: 1, offset: f.track.offset,
		status: align.TrackStatus{State: align.StateLocked}}
	f.source.track.Store(tr)
	f.session.sources = map[string]*source{f.source.profile.ID: f.source}
	bounds, ok := f.ring.Bounds()
	if !ok {
		t.Fatal("fixture ring has no bounds")
	}
	// Legacy id-less events remain accepted for ChatHighlights compatibility,
	// but they never reach the qualified scoring buckets.
	if !f.session.AddChat(ChatEvent{SourceID: f.source.profile.ID, ReceivedAt: bounds.Arrival}) {
		t.Fatal("legacy empty-ID event was rejected")
	}
	for _, bucket := range f.session.chat.qualified {
		if len(bucket) != 0 {
			t.Fatalf("empty ID reached scoring buckets: %+v", bucket)
		}
	}
	if !f.session.AddChat(ChatEvent{SourceID: f.source.profile.ID, ID: "m1", ReceivedAt: bounds.Arrival}) {
		t.Fatal("valid chat event rejected")
	}
	foundV1 := false
	for _, bucket := range f.session.chat.qualified {
		for key, count := range bucket {
			if key.qual == q && key.version == 1 && count == 1 {
				foundV1 = true
			}
		}
	}
	if !foundV1 {
		t.Fatalf("qualified v1 message missing: %+v", f.session.chat.qualified)
	}
	// Bump the tracker version on the same admission/qualification token.
	tr2 := *tr
	tr2.version = 2
	f.source.track.Store(&tr2)
	versions, filter := f.session.chatActiveVersions()
	if !filter || versions[q] != 2 {
		t.Fatalf("active versions did not expose bumped version: %v %v", filter, versions)
	}
	_ = f.session.scorePeaks()
	for _, bucket := range f.session.chat.qualified {
		for key := range bucket {
			if key.version == 1 {
				t.Fatalf("stale tracking version remained after bump: %+v", key)
			}
		}
	}
	unlocked := tr2
	unlocked.status = align.TrackStatus{}
	f.source.track.Store(&unlocked)
	if active, _ := f.session.chatActiveVersions(); len(active) != 0 {
		t.Fatal("unlocked source remained eligible for chat scoring")
	}
}
