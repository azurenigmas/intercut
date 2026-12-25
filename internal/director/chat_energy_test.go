package director

import (
	"math"
	"testing"
)

func baselineEnergyInputs() ([]float64, []Segment) {
	rms := make([]float64, 300) // 20ms -> 6s
	for i := range rms {
		switch {
		case i < 50:
			rms[i] = 0.02
		case i >= 80 && i < 140:
			rms[i] = 0.19
		case i >= 200 && i < 260:
			rms[i] = 0.31
		default:
			rms[i] = 0.05
		}
	}
	segs := []Segment{
		{CasterID: "official", StartMs: 900, EndMs: 2600, Text: "这波团灭五杀非常漂亮"},
		{CasterID: "official", StartMs: 4100, EndMs: 5600, Text: "抢龙了风暴龙王被惩击拿下"},
		{CasterID: "off", StartMs: 100, EndMs: 900, Text: "抢龙团灭"},
		{CasterID: "a", StartMs: 4200, EndMs: 5600, Text: "五杀团灭一波", EnergyScore: 1.4},
		{CasterID: "b", StartMs: 4300, EndMs: 5500, Text: "反打秒了", EnergyScore: 1.3},
		{CasterID: "c", StartMs: 4400, EndMs: 5300, Text: "水晶", EnergyScore: 1.2},
	}
	return rms, segs
}

func assertCurveBits(t *testing.T, got, want GameEnergyCurve) {
	t.Helper()
	if got.OriginMs != want.OriginMs || got.StepMs != want.StepMs || len(got.Values) != len(want.Values) {
		t.Fatalf("curve shape got (%d,%d,%d) want (%d,%d,%d)", got.OriginMs, got.StepMs, len(got.Values), want.OriginMs, want.StepMs, len(want.Values))
	}
	for i := range got.Values {
		if math.Float64bits(got.Values[i]) != math.Float64bits(want.Values[i]) {
			t.Fatalf("bin %d differs: got %.17g want %.17g", i, got.Values[i], want.Values[i])
		}
	}
}

func TestBuildGameEnergyCurveWithChatMatchesFixedBaselineWithoutValidPeaks(t *testing.T) {
	rms, segs := baselineEnergyInputs()
	baselines := []struct {
		name string
		got  GameEnergyCurve
		want []float64
	}{
		{"official", BuildGameEnergyCurve("official", segs, 0, 20, rms, 0, 6500), []float64{0.582, 0.647, 0.534, 0.42, 0.64, 0.58, 0.173, 0}},
		{"noofficial", BuildGameEnergyCurve("", segs, 0, 20, nil, 0, 6500), []float64{0, 0, 0, 0.225, 0.675, 0.675, 0.225, 0}},
		{"odd", BuildGameEnergyCurve("official", segs, 1000, 20, rms, 500, 4800), []float64{0.55, 0.586, 0.621, 0.647, 0.617, 0.483}},
		{"empty", BuildGameEnergyCurve("official", segs, 0, 20, rms, 3000, 3000), nil},
	}
	for _, base := range baselines {
		if base.got.Values == nil && base.want != nil || len(base.got.Values) != len(base.want) {
			t.Fatalf("%s: unexpected baseline values %v", base.name, base.got.Values)
		}
		for i, v := range base.want {
			if math.Float64bits(base.got.Values[i]) != math.Float64bits(v) {
				t.Fatalf("%s baseline changed at %d: got %.17g want %.17g", base.name, i, base.got.Values[i], v)
			}
		}
	}

	// nil, empty, and invalid peaks must stay bit-identical to the pre-change curve.
	invalidPeaks := []ChatPeak{
		{TimelineMS: 1000, RoomCount: 1, Messages: 100}, // single room rejected
		{TimelineMS: 2000, RoomCount: 2, Messages: 5},   // below minimum 6 messages
		{TimelineMS: 3000, RoomCount: 0, Messages: 0},
	}
	checkSame := []struct {
		name string
		args func() GameEnergyCurve
		want GameEnergyCurve
	}{
		{"official", func() GameEnergyCurve {
			return BuildGameEnergyCurveWithChat("official", segs, 0, 20, rms, 0, 6500, nil)
		}, baselines[0].got},
		{"invalid", func() GameEnergyCurve {
			return BuildGameEnergyCurveWithChat("official", segs, 0, 20, rms, 0, 6500, invalidPeaks)
		}, baselines[0].got},
		{"noofficial", func() GameEnergyCurve {
			return BuildGameEnergyCurveWithChat("", segs, 0, 20, nil, 0, 6500, []ChatPeak{})
		}, baselines[1].got},
		{"odd", func() GameEnergyCurve {
			return BuildGameEnergyCurveWithChat("official", segs, 1000, 20, rms, 500, 4800, invalidPeaks)
		}, baselines[2].got},
		{"empty", func() GameEnergyCurve {
			return BuildGameEnergyCurveWithChat("official", segs, 0, 20, rms, 3000, 3000, []ChatPeak{{TimelineMS: 3000, RoomCount: 5, Messages: 50}})
		}, baselines[3].got},
	}
	for _, tc := range checkSame {
		assertCurveBits(t, tc.args(), tc.want)
	}
}

func TestBuildGameEnergyCurveWithChatContributionWindowAndMax(t *testing.T) {
	// Two rooms with the cold baseline of three messages each gives weight 0.10.
	peak := []ChatPeak{{TimelineMS: 5000, RoomCount: 2, Messages: 6}}
	curve := BuildGameEnergyCurveWithChat("", nil, 0, 0, nil, 0, 10000, peak)
	want := []float64{0, 0, 0.025, 0.075, 0.1, 0.1, 0.075, 0.025, 0, 0, 0}
	assertCurveBits(t, curve, GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: want})

	// Non-second-aligned peak clips partial seconds at both edges of [T-2000, T+2000).
	partial := BuildGameEnergyCurveWithChat("", nil, 0, 0, nil, 0, 10000, []ChatPeak{{TimelineMS: 4500, RoomCount: 2, Messages: 6}})
	// raw chat buckets: b2 .05, b3 .10, b4 .10, b5 .10, b6 .05
	wantPartial := []float64{0, 0.013, 0.05, 0.088, 0.1, 0.088, 0.05, 0.013, 0, 0, 0}
	assertCurveBits(t, partial, GameEnergyCurve{OriginMs: 0, StepMs: 1000, Values: wantPartial})

	// Multiple overlapping peaks use the maximum per bucket, never the sum.
	weak := ChatPeak{TimelineMS: 5000, RoomCount: 2, Messages: 6}     // .10
	strong := ChatPeak{TimelineMS: 5000, RoomCount: 9, Messages: 100} // capped .25
	onlyStrong := BuildGameEnergyCurveWithChat("", nil, 0, 0, nil, 0, 10000, []ChatPeak{strong})
	both := BuildGameEnergyCurveWithChat("", nil, 0, 0, nil, 0, 10000, []ChatPeak{weak, strong})
	assertCurveBits(t, both, onlyStrong)
	if onlyStrong.Values[4] <= curve.Values[4] {
		t.Fatalf("stronger peak did not raise bucket: weak=%.3f strong=%.3f", curve.Values[4], onlyStrong.Values[4])
	}

	// Expired/future/out-of-window peaks leave the curve bit-identical to no peaks.
	rms, segs := baselineEnergyInputs()
	base := BuildGameEnergyCurveWithChat("official", segs, 0, 20, rms, 0, 6500, nil)
	outside := BuildGameEnergyCurveWithChat("official", segs, 0, 20, rms, 0, 6500, []ChatPeak{
		{TimelineMS: -2500, RoomCount: 4, Messages: 30},
		{TimelineMS: 8500, RoomCount: 4, Messages: 30},
		{TimelineMS: 20000, RoomCount: 4, Messages: 30},
	})
	assertCurveBits(t, outside, base)

	// Chat increment is allowed even without an official stream.
	noOfficial := BuildGameEnergyCurveWithChat("", nil, 0, 0, nil, 0, 10000, peak)
	if noOfficial.Values[4] <= 0 {
		t.Fatalf("chat-only increment missing without official: %v", noOfficial.Values)
	}
}

func TestChatOnlyEvidenceCannotCreateHighlight(t *testing.T) {
	anchor := Segment{CasterID: "a", StartMs: 1000, EndMs: 4000, Text: "这波团灭对面", CleanStart: true, CleanEnd: true, EnergyScore: 1.4}
	if _, ok := ClassifyHighlight(anchor, Evidence{ChatRooms: 2, ChatMessages: 12}, nil); ok {
		t.Fatal("chat alone must not create a highlight")
	}
}
