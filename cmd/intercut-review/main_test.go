package main

import (
	"slices"
	"testing"
)

func TestTierSequence(t *testing.T) {
	events := []event{{Reason: "start"}, {Reason: "mode", Delay: 60}, {Reason: "delay", Delay: 30}, {Reason: "delay", Delay: 12}, {Reason: "start", Delay: 12}, {Reason: "delay", Delay: 60}}
	want := []int{60, 30, 12, 60}
	var got report
	for _, e := range events {
		got.recordTier(e)
	}
	if !slices.Equal(got.Tiers, want) || !slices.Equal(got.Delays, []int{0, 60, 30, 12, 12, 60}) {
		t.Fatal(got)
	}
	for _, replace := range []event{{Reason: "start", Delay: 30}, {Reason: "mode"}, {Reason: "delay", Delay: 12}} {
		var r report
		for i, e := range events {
			if i == 4 {
				e = replace
			}
			r.recordTier(e)
		}
		if slices.Equal(r.Tiers, want) {
			t.Fatal("masked an unexpected mode change", replace)
		}
	}
}
