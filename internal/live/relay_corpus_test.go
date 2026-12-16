package live

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/azurenigmas/intercut/internal/asr"
	"github.com/azurenigmas/intercut/internal/director"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

type relayRecording struct {
	ID           string
	pcm          *ingest.PCMBuffer
	levels       []float32
	probs        []float32
	auditProbs   []float32
	Seconds      int
	Segments     []director.Segment
	RMS          []float64
	Guard, Audit []speechSpan
	raw          []speechSpan
	available    []int64
}

// Match each published transcript to its original native VAD interval.
// Only the elapsed wall time is replayed, never the trace's source or text.
func recognitionLags(t *testing.T, path string) []int64 {
	t.Helper()
	if path == "" {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	type key struct {
		source      string
		first, last int64
	}
	pending := make(map[key]int64)
	var lags []int64
	d := json.NewDecoder(f)
	for {
		var e struct {
			Event, Source string
			Wall          int64 `json:"wall_ms"`
			Span          speechSpan
			Segment       director.Segment
		}
		if err := d.Decode(&e); err == io.EOF {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		switch e.Event {
		case "vad_span":
			pending[key{e.Source, e.Span.Start / 16, e.Span.End / 16}] = e.Wall
		case "utterance":
			k := key{e.Source, e.Segment.SourceStart, e.Segment.SourceEnd}
			if at, ok := pending[k]; ok && at <= e.Wall {
				lags = append(lags, e.Wall-at)
				delete(pending, k)
			}
		}
	}
	if len(lags) == 0 {
		t.Fatal("no matching native VAD / ASR events in trace")
	}
	return lags
}

func (r *relayRecording) publicationTimes(lags []int64, lane int) {
	r.available = make([]int64, len(r.Segments))
	var previous int64
	for i, s := range r.Segments {
		lag := int64(600)
		if len(lags) > 0 {
			// Include the segmentation close delay before the measured RPC.
			lag = 360 + lags[(lane+i)%len(lags)]
		}
		previous = max(previous, s.EndMs+lag)
		r.available[i] = previous
	}
}

// The audit track has a different frame phase and sensitivity. Its
// disagreements are review flags, never a source of planning evidence.
func intersects(spans []speechSpan, from, to int64) bool {
	for _, s := range spans {
		if s.Start*3 >= to {
			return false
		}
		if s.End*3 > from {
			return true
		}
	}
	return false
}

func readCorpus(t *testing.T, path string, v any) {
	t.Helper()
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(b, v); e != nil {
		t.Fatal(e)
	}
}

func readScores(t *testing.T, path string, end, hopMS int64) []float32 {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	scores := make([]float32, len(data)/4)
	if len(data)%4 != 0 || int64(len(scores)) < end/hopMS {
		t.Fatalf("incomplete scores: %s", path)
	}
	if _, err = binary.Decode(data, binary.LittleEndian, scores); err != nil {
		t.Fatal(err)
	}
	for _, v := range scores {
		if !(v >= 0 && v <= 1) {
			t.Fatalf("bad probability: %s", path)
		}
	}
	return scores
}

// Six 16ms hops around the audible fade. This detector uses a separate
// 8ms-shifted run, never the array used to admit or rank a cut.
func (r *relayRecording) auditScore(sample int64) float32 {
	i := sample / (48 * 16)
	var sum float32
	for _, v := range r.auditProbs[i-2 : i+4] {
		sum += v
	}
	return sum / 6
}

// TestRelayCorpus uses recordings without an official reference. As in
// TestRecordedRelay, decoder readiness and PCM at the seam are fixtures.
func TestRelayCorpus(t *testing.T) {
	dir := os.Getenv("INTERCUT_RELAY_CORPUS")
	if dir == "" {
		t.Skip("set INTERCUT_RELAY_CORPUS to local synchronized recordings")
	}
	lags := recognitionLags(t, os.Getenv("INTERCUT_RELAY_LATENCY_TRACE"))
	if len(lags) > 0 {
		t.Logf("replaying %d observed recognition delays", len(lags))
	}
	paths, e := filepath.Glob(filepath.Join(dir, "*.case"))
	if e != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %s %v", dir, e)
	}
	for _, path := range paths {
		name := strings.TrimSuffix(filepath.Base(path), ".case")
		t.Run(name, func(t *testing.T) {
			var c struct {
				IDs        []string
				Start, End int64
			}
			readCorpus(t, path, &c)
			if len(c.IDs) < 2 || c.Start < 1000 || c.End <= c.Start {
				t.Fatal("invalid recording range")
			}
			rec := map[string]*relayRecording{}
			for lane, id := range c.IDs {
				var r relayRecording
				readCorpus(t, filepath.Join(dir, id+".aligned"), &r)
				if r.ID != id || int64(r.Seconds)*1000 < c.End || len(r.Audit) == 0 || len(r.Guard) == 0 {
					t.Fatalf("missing data for %s", id)
				}
				for i, s := range r.Segments {
					r.Segments[i].IsAdOrFiller = asr.IsAdOrFillerText(s.Text, float64(s.EndMs-s.StartMs)/1000)
					r.raw = append(r.raw, speechSpan{s.StartMs * 16, s.EndMs * 16})
				}
				r.publicationTimes(lags, lane)
				r.probs = readScores(t, filepath.Join(dir, id+".probs"), c.End, 16)
				r.auditProbs = readScores(t, filepath.Join(dir, id+".audit"), c.End, 16)
				silero := readScores(t, filepath.Join(dir, id+".sil"), c.End, 32)
				r.levels = pauseLevels(r.RMS, r.probs, silero)
				pcmDir := os.Getenv("INTERCUT_RELAY_PCM")
				if pcmDir == "" {
					pcmDir = dir
				}
				// One read-only, aligned mono recording per lane. The director
				// reads only the start of a published, closed utterance.
				f, err := os.Open(filepath.Join(pcmDir, id+".pcm"))
				if err != nil {
					t.Fatal(err)
				}
				buf := make([]float32, r.Seconds*analysisRate)
				err = binary.Read(f, binary.LittleEndian, buf)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
				r.pcm = ingest.NewPCMBuffer(1, int64(len(buf)))
				r.pcm.Add(ingest.PCM{Samples: buf})
				rec[id] = &r
			}
			run := func(t *testing.T, ids []string) {
				for _, delay := range []int{12, 30, 60} {
					t.Run(fmt.Sprint(delay), func(t *testing.T) { replayCorpus(t, ids, rec, c.Start, c.End, delay) })
				}
			}
			if os.Getenv("INTERCUT_ROTATE_START") == "1" {
				for i, id := range c.IDs {
					ids := append(slices.Clone(c.IDs[i:]), c.IDs[:i]...)
					t.Run(id, func(t *testing.T) { run(t, ids) })
				}
			} else {
				run(t, c.IDs)
			}
		})
	}
}

// Only publish closed phrases behind the simulated recognition frontier.
// Hold back unclassified audio during an unfinished VAD activation.
func (r *relayRecording) publish(src *source, frontier int64) {
	end := frontier * 16
	count := 0
	for count < len(r.Segments) && r.available[count] <= frontier {
		count++
	}
	src.speech.Store(&speechView{version: 1, segments: r.Segments[:count], rms: r.RMS[:min(int64(len(r.RMS)), end/vadBlock)]})
	raw, covered := closedSpeech(r.raw, end)
	var pauses *pauseMap
	if r.levels != nil {
		pauses = &pauseMap{speech: r.probs[:min(int64(len(r.probs)), end/256)], levels: r.levels[:min(int64(len(r.levels)), end/(vadBlock/2))]}
	}
	src.track.Load().lane.safety.Store(&nativeSpeechView{covered: covered, raw: raw, pauses: pauses})
}

func closedSpeech(spans []speechSpan, end int64) ([]speechSpan, int64) {
	limit := end - 360*16
	for i, s := range spans {
		if s.End > limit {
			return spans[:i], min(limit, s.Start)
		}
	}
	return spans, limit
}

func replayCorpus(t *testing.T, ids []string, rec map[string]*relayRecording, start, end int64, delay int) {
	p := fixtureProgramme(t, delay, end/1000+65, append([]string{"ref"}, ids...)...)
	delete(p.session.sources, "ref")
	for id, r := range rec {
		p.session.sources[id].track.Load().lane.pcm = r.pcm
	}
	p.active = decodedSlot(p.session.sources[ids[0]], start*48)
	p.lastCut = start * 48
	last := start * 48
	var holds []int64
	var outgoing []string
	var flags, late, early, single, high, moderate int
	speakers := map[string]int{}
	b := media.Budget(delay)
	for now := start; now < end; now += 450 {
		p.cursor, p.rendered = now*48, now*48
		for id, r := range rec {
			r.publish(p.session.sources[id], min(end, now+(b.Delay-b.Master).Milliseconds()-900))
		}
		n := p.plan()
		if n == nil {
			continue
		}
		out, in := p.active.source.profile.ID, n.source.profile.ID
		half := int64(media.LiveFade / 2)
		if n.mode != "mpc" || in == out || intersects(rec[out].raw, n.oldAt-half, n.videoAt+half) || intersects(rec[in].raw, n.newAt-half, n.videoAt+half) {
			t.Fatalf("invalid transition at %d %s to %s", now, out, in)
		}
		risk := intersects(rec[out].Audit, n.oldAt-half, n.videoAt+half) || intersects(rec[in].Audit, n.newAt-half, n.videoAt+half)
		if risk {
			flags++
		}
		score := max(rec[out].auditScore(n.oldAt), rec[in].auditScore(n.newAt))
		if score >= .7 {
			high++
		}
		if score >= .5 {
			moderate++
		}
		var next director.Segment
		for _, s := range rec[in].Segments {
			if s.StartMs*48 > n.videoAt {
				next = s
				break
			}
		}
		if next.EndMs == 0 || !next.LiveCandidate() || next.EndMs > end {
			t.Fatalf("no complete entry at %d %+v", now, next)
		}
		lead := next.StartMs - n.videoAt/48
		if lead > 600 {
			early++
		}
		if lead < 144 {
			late++
		}
		count := 0
		for _, s := range rec[out].Segments {
			if s.StartMs*48 >= last && s.EndMs*48 <= n.oldAt {
				count++
			}
		}
		if count == 1 {
			single++
		}
		if len(holds) > 0 && count == 0 {
			t.Fatal("empty shot")
		}
		if os.Getenv("INTERCUT_RELAY_DETAIL") == "1" {
			t.Logf("%d %s>%s lead=%d risk=%t audit=%.3f audio=%d %s", n.videoAt/48, out, in, lead, risk, score, n.oldAt, next.Text)
		}
		outgoing = append(outgoing, out)
		speakers[in]++
		holds = append(holds, (n.oldAt-last)/48)
		last = n.oldAt
		now = commitFixture(t, p, n) / 48
	}
	holds = append(holds, end-last/48)
	if os.Getenv("INTERCUT_RELAY_DETAIL") == "1" {
		t.Logf("holds=%v", holds)
		// Diagnose long holds only after playback. Grant every source its
		// entire transcript, ignoring online recognition latency, duplicate
		// suppression, return cooldown and decoder readiness.
		for id, r := range rec {
			r.publish(p.session.sources[id], end+2000)
		}
		from := start
		outgoing = append(outgoing, p.active.source.profile.ID)
		for i, ms := range holds {
			if ms >= 90000 {
				id := outgoing[i]
				out := p.session.sources[id].track.Load()
				earliest := firstPossibleExit(p, rec, id, out, from, from+ms)
				t.Logf("long shot=%s duration=%d from=%d possible_after_ms=%d", id, ms, from, earliest)
			}
			from += ms
		}
	}
	slices.Sort(holds)
	t.Logf("delay=%d duration=%d cuts=%d flags=%d early=%d late=%d single=%d p50=%d p95=%d max=%d ten50=%d ten70=%d speakers=%v", delay, end-start, len(holds)-1, flags, early, late, single, holds[len(holds)/2], holds[len(holds)*95/100], holds[len(holds)-1], moderate, high, speakers)
	if late > 0 || high > 0 {
		t.Errorf("review required: %d short pre-rolls, %d high shifted VAD scores", late, high)
	}
}

// Find the first possible pause leading to a complete alternative phrase,
// ignoring the last three seconds to exclude the planned exit itself.
// This is a diagnostic for the selected source, not a global optimum.
func firstPossibleExit(p *programme, rec map[string]*relayRecording, id string, out *tracking, from, until int64) int64 {
	c := policy(p.delay)
	limit := (until - 3000) * 48
	first := limit
	for other, r := range rec {
		if other == id {
			continue
		}
		in := p.session.sources[other].track.Load()
		for _, s := range r.Segments {
			if s.StartMs <= from || s.StartMs-relayLead(in) >= first/48 || s.EndMs-s.StartMs > c.HardMaxTurnMs || !s.LiveCandidate() {
				continue
			}
			through := (s.StartMs - onsetGuardMS) * 48
			lo := max(from+c.MinTurnMs, s.StartMs-relayLead(in)) * 48
			hi := min(first-1, relayLatest(in, through))
			if at, ok := relaySeam(out, in, lo, lo, hi, through); ok {
				first = at
			}
		}
	}
	if first == limit {
		return -1
	}
	return first/48 - from
}

func TestRelayLatencyTrace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "trace.jsonl")
	trace := `{"event":"vad_span","wall_ms":12,"source":"a","span":{"start":160,"end":480}}
{"event":"vad_span","wall_ms":18,"source":"b","span":{"start":160,"end":480}}
{"event":"utterance","wall_ms":1012,"source":"a","segment":{"source_start":10,"source_end":30}}
{"event":"utterance","wall_ms":2020,"source":"a","segment":{"source_start":10,"source_end":30}}
{"event":"vad_span","wall_ms":3000,"source":"b","span":{"start":320,"end":640}}
{"event":"utterance","wall_ms":3020,"source":"b","segment":{"source_start":20,"source_end":40}}
`
	if err := os.WriteFile(path, []byte(trace), 0600); err != nil {
		t.Fatal(err)
	}
	lags := recognitionLags(t, path)
	if !slices.Equal(lags, []int64{1000, 20}) {
		t.Fatal(lags)
	}
	r := relayRecording{Segments: []director.Segment{{EndMs: 1000}, {EndMs: 1800}}}
	r.publicationTimes(lags, 0)
	if !slices.Equal(r.available, []int64{2360, 2360}) {
		t.Fatal(r.available)
	}
	r.publicationTimes(lags, 1)
	if !slices.Equal(r.available, []int64{1380, 3160}) {
		t.Fatal(r.available)
	}
	r.publicationTimes(nil, 0)
	if !slices.Equal(r.available, []int64{1600, 2400}) {
		t.Fatal(r.available)
	}
}
