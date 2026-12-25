package live

import (
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/azurenigmas/intercut/internal/director"
)

// Replay the same annotated match at each tier. The ring, clocks and decoded
// slots are fixtures, only the VAD/ASR input comes from the local recording.
func TestRecordedRelay(t *testing.T) {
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
		Segments []director.Segment
		End      int64 `json:"window_end_ms"`
	}
	if err = json.Unmarshal(data, &sample); err != nil {
		t.Fatal(err)
	}
	for _, delay := range []int{12, 30, 60} {
		p := fixtureProgramme(t, delay, sample.End/1000+1, "ref", "kewen", "naigai", "shijian", "shuye")
		for id, src := range p.session.sources {
			name := id
			if id == "ref" {
				name = "official"
			}
			v := &speechView{version: 1}
			safety := &nativeSpeechView{covered: sample.End * 16}
			for _, seg := range sample.Segments {
				if seg.CasterID != name {
					continue
				}
				seg.CasterID = id
				seg.SourceStart, seg.SourceEnd = seg.StartMs, seg.EndMs
				// The cache includes a few utterances crossing the end of
				// the recording. Keep them in the native guard only.
				if seg.EndMs <= sample.End {
					v.segments = append(v.segments, seg)
				}
				safety.raw = append(safety.raw, speechSpan{seg.StartMs * 16, seg.EndMs * 16})
			}
			src.track.Load().lane.safety.Store(safety)
			src.speech.Store(v)
		}
		var holds []int
		var last int64
		single := 0
		exposure := map[string]int64{}
		rewards := map[string]int{}
		measure := func(src *source, until int64) {
			holds = append(holds, int(until-last))
			exposure[src.profile.ID] += until - last
			if src.profile.IsOfficial {
				return
			}
			count := 0
			for _, seg := range src.speech.Load().segments {
				if seg.StartMs >= last && seg.EndMs <= until {
					count++
				}
			}
			if count == 1 {
				single++
			}
			if count == 0 {
				t.Errorf("%d: no complete utterance on %s between %d and %d", delay, src.profile.ID, last, until)
			}
		}
		speakers := map[string]int{}
		for now := int64(500); now < sample.End; now += 450 {
			p.cursor = now * 48
			p.rendered = p.cursor
			n := p.plan()
			if n == nil {
				continue
			}
			if n.mode != "mpc" || n.source == p.active.source || !quietRange(n.track, n.oldAt, n.videoAt) || !quietRange(p.active.track, n.oldAt, n.videoAt) {
				t.Fatalf("invalid cut %+v", n)
			}
			outgoing := p.active.source
			now = commitFixture(t, p, n) / 48
			if n.bonusKind != "" {
				rewards[n.bonusKind]++
			}
			speakers[n.source.profile.ID]++
			measure(outgoing, now)
			last = now
		}
		measure(p.active.source, sample.End)
		sort.Ints(holds)
		// These are regression limits on this one fixture, never cut timers.
		limit := map[int]struct{ cuts, single, longest, p95 int }{
			12: {40, 13, 62000, 55000},
			30: {55, 25, 45000, 40000},
			60: {60, 32, 40000, 28000},
		}[delay]
		if sample.End == 773000 && len(sample.Segments) == 419 && (len(speakers) != 4 || len(holds)-1 < limit.cuts || single < limit.single || holds[len(holds)-1] > limit.longest || holds[len(holds)*95/100] > limit.p95) {
			t.Errorf("%ds: relay stalled, %d cuts, longest hold %dms, speakers %v", delay, len(holds)-1, holds[len(holds)-1], speakers)
		}
		t.Logf("delay=%d duration=%dms cuts=%d single=%d p50=%dms p95=%dms max=%dms speakers=%v", delay, sample.End, len(holds)-1, single, holds[len(holds)/2], holds[len(holds)*95/100], holds[len(holds)-1], speakers)
		t.Logf("exposure_ms=%v rewarded_cuts=%v", exposure, rewards)
	}
}
