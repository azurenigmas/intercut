package director

import (
	"encoding/json"
	"math"
	"os"
	"testing"
)

func TestPreferenceShares(t *testing.T) {
	profiles := []CasterProfile{{CasterID: "a", PreferenceWeight: 2}, {CasterID: "b"}, {CasterID: "c"}, {CasterID: "official", IsOfficial: true}, {CasterID: "muted", Muted: true}}
	pool := newCasterPool(profiles)
	if len(pool.targetShare) != 3 || pool.targetShare["a"] != .5 || pool.targetShare["b"] != .25 || pool.targetShare["c"] != .25 {
		t.Fatal(pool.targetShare)
	}
	var segs []Segment
	for start := int64(0); start < 600000; start += 6000 {
		for _, id := range []string{"a", "b", "c"} {
			segs = append(segs, Segment{CasterID: id, StartMs: start + 200, EndMs: start + 5200, CleanStart: true, CleanEnd: true, EnergyScore: 1})
		}
	}
	shares := checkShares(t, profiles, segs, 600000, GameEnergyCurve{})
	for id, target := range pool.targetShare {
		if math.Abs(shares[id]-target) > .06 {
			t.Errorf("equal candidates: %s got %.3f want within 6 points of %.3f", id, shares[id], target)
		}
	}
	profiles[0].PreferenceWeight = 1
	for id, target := range newCasterPool(profiles).targetShare {
		if target != 1.0/3 {
			t.Errorf("default %s: %v", id, target)
		}
	}

}

func checkShares(t *testing.T, profiles []CasterProfile, segs []Segment, end int64, curve GameEnergyCurve) map[string]float64 {
	t.Helper()
	plan, err := NewMPCScheduler(DefaultMPCOptions(), nil, curve).Schedule(profiles, segs, 0, end)
	if err != nil {
		t.Fatal(err)
	}
	shares := map[string]float64{}
	var total int64
	for _, cut := range plan.Cuts {
		if cut.CasterID == "official" {
			continue
		}
		d := cut.TimelineOut - cut.TimelineIn
		total += d
		shares[cut.CasterID] += float64(d)
	}
	if total == 0 {
		t.Fatal("no commentary")
	}
	for id := range shares {
		shares[id] /= float64(total)
	}
	t.Logf("commentary=%dms shares=%v", total, shares)
	return shares
}

func TestRecordedPreferenceShares(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SAMPLES") != "1" {
		t.Skip("local offline segments")
	}
	data, err := os.ReadFile("../../data/output/offline/segments.json")
	if os.IsNotExist(err) {
		t.Skip("no local offline segments")
	}
	if err != nil {
		t.Fatal(err)
	}
	var sample struct {
		Segments []Segment
		End      int64           `json:"window_end_ms"`
		Curve    GameEnergyCurve `json:"game_energy"`
	}
	if err = json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	profiles := []CasterProfile{{CasterID: "kewen"}, {CasterID: "naigai"}, {CasterID: "shijian"}, {CasterID: "official", IsOfficial: true}}
	for _, weight := range []float64{.5, 1, 2} {
		profiles[0].PreferenceWeight = weight
		t.Log("kewen weight", weight)
		checkShares(t, profiles, sample.Segments, sample.End, sample.Curve)
	}
}
