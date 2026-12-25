package live

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/director"
)

func testQual(id uint64, caster, roomKey string) *qualification {
	q := &qualification{id: id, caster: caster, label: "c" + itoa(int(id)), roomKey: roomKey}
	q.alive.Store(true)
	return q
}

func TestChatPeaksIsolatedByQualification(t *testing.T) {
	var r chatRadar
	qa, qb := testQual(1, "a", "huya:1"), testQual(2, "b", "douyu:2")
	// Steady background traffic establishes each room's own baseline.
	for i := int64(0); i < 12; i++ {
		for k := 0; k < 3; k++ {
			r.addQualified(qa, i*2000)
			r.addQualified(qb, i*2000)
		}
	}
	if peaks, _ := r.scorePeaks(14); len(peaks) != 0 {
		t.Fatalf("steady traffic produced a peak: %+v", peaks)
	}
	// A burst in two adjacent buckets in both rooms closes as one peak.
	for i := int64(20); i <= 21; i++ {
		for k := 0; k < 8; k++ {
			r.addQualified(qa, i*2000)
			r.addQualified(qb, i*2000)
		}
	}
	peaks, rev := r.scorePeaks(23)
	if len(peaks) != 1 || peaks[0].timelineMS != 42000 || len(peaks[0].rooms) != 2 || peaks[0].messages != 32 {
		t.Fatalf("unexpected peak %+v", peaks)
	}
	if rev == 0 {
		t.Fatal("missing input revision")
	}
	// Cached snapshot is reused for an unchanged revision and bucket.
	again, rev2 := r.scorePeaks(23)
	if rev2 != rev || len(again) != 1 || again[0].timelineMS != 42000 {
		t.Fatal("snapshot was not reused")
	}
	// Revoking one participating qualification invalidates the peak at once.
	qb.alive.Store(false)
	if peaks, _ := r.scorePeaks(23); len(peaks) != 0 {
		t.Fatalf("revoked qualification still counts: %+v", peaks)
	}
	qb.alive.Store(true)
	if peaks, _ := r.scorePeaks(23); len(peaks) != 1 {
		t.Fatal("peak lost after restore")
	}
	// Two qualifications of the same platform room collapse into one room.
	qb2 := testQual(3, "b2", "huya:1")
	for i := int64(20); i <= 21; i++ {
		for k := 0; k < 8; k++ {
			r.addQualified(qb2, i*2000)
		}
	}
	peaks, _ = r.scorePeaks(23)
	if len(peaks) != 1 || len(peaks[0].rooms) != 2 || peaks[0].messages != 32 {
		t.Fatalf("duplicate room was counted twice: %+v", peaks)
	}
	for _, room := range peaks[0].rooms {
		if room.roomKey == "huya:1" && room.count != 16 {
			t.Fatalf("room count summed across qualifications: %+v", room)
		}
	}
	// A single room alone can never form a peak.
	var one chatRadar
	qc := testQual(4, "c", "bilibili:3")
	for i := int64(0); i < 12; i++ {
		for k := 0; k < 3; k++ {
			one.addQualified(qc, i*2000)
		}
	}
	for i := int64(20); i <= 21; i++ {
		for k := 0; k < 20; k++ {
			one.addQualified(qc, i*2000)
		}
	}
	if peaks, _ := one.scorePeaks(23); len(peaks) != 0 {
		t.Fatalf("single room produced a cross-room peak: %+v", peaks)
	}
	// Messages without a live qualification or with an invalid time are refused.
	dead := testQual(5, "d", "huya:9")
	dead.alive.Store(false)
	if r.addQualified(dead, 42000) || r.addQualified(nil, 42000) || r.addQualified(qa, -1) {
		t.Fatal("invalid chat contribution was accepted")
	}
	// Expired buckets disappear with the clock.
	if peaks, _ := r.scorePeaks(200); len(peaks) != 0 {
		t.Fatalf("expired peak retained: %+v", peaks)
	}
}

func TestChatCurvePeaksFilterWindowAndRevocation(t *testing.T) {
	s := &Session{ctx: t.Context(), start: time.Now().Add(-60 * time.Second)}
	qa, qb := testQual(11, "a", "huya:1"), testQual(12, "b", "douyu:2")
	for i := int64(0); i < 12; i++ {
		for k := 0; k < 3; k++ {
			s.chat.addQualified(qa, i*2000)
			s.chat.addQualified(qb, i*2000)
		}
	}
	for i := int64(20); i <= 21; i++ {
		for k := 0; k < 8; k++ {
			s.chat.addQualified(qa, i*2000)
			s.chat.addQualified(qb, i*2000)
		}
	}
	peaks := s.chatCurvePeaks(40000, 44000)
	if len(peaks) != 1 || peaks[0] != (director.ChatPeak{TimelineMS: 42000, RoomCount: 2, Messages: 32}) {
		t.Fatalf("unexpected curve peaks %+v", peaks)
	}
	if got := s.chatCurvePeaks(60000, 64000); len(got) != 0 {
		t.Fatalf("window outside the peak received it: %+v", got)
	}
	qa.alive.Store(false)
	if got := s.chatCurvePeaks(40000, 44000); len(got) != 0 {
		t.Fatalf("revoked room still counted: %+v", got)
	}
}

func TestCappedBonusAndReasonPriority(t *testing.T) {
	if got := cappedBonus(0, 0.28); got != 0.28 {
		t.Fatalf("first bonus %v", got)
	}
	if got := cappedBonus(0.28, 0.28); abs(got-0.07) > 1e-9 {
		t.Fatalf("cumulative cap %v", got)
	}
	if got := cappedBonus(director.BonusCumulativeMax, 0.28); got != 0 {
		t.Fatalf("exhausted budget %v", got)
	}
	if got := cappedBonus(0, -1); got != 0 {
		t.Fatalf("negative bonus %v", got)
	}
	cases := []struct {
		bonusKind string
		edl       string
		reason    string
		mask      uint32
	}{
		{"boomerang", "mpc-climax", ReasonBoomerang, EvidenceBoomerang},
		{"contrast", "mpc-climax", ReasonContrast, EvidenceContrast},
		{"complementary", "", ReasonComplementary, EvidenceComplementary},
		{"", "mpc-climax", ReasonClimax, EvidenceClimax},
		{"", "mpc-fairness", ReasonFairness, EvidenceFairness},
		{"", "mpc-dp", ReasonRelay, EvidenceRelay},
		{"", "", ReasonRelay, EvidenceRelay},
	}
	for _, c := range cases {
		reason, mask := mpcReason(c.bonusKind, c.edl)
		if reason != c.reason || mask != c.mask {
			t.Errorf("mpcReason(%q,%q) = %q,%d want %q,%d", c.bonusKind, c.edl, reason, mask, c.reason, c.mask)
		}
		if got := maskTags(mask); len(got) != 1 {
			t.Errorf("maskTags(%d) = %v", mask, got)
		}
	}
}
