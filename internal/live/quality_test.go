package live

import (
	"os"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestQualityOrder(t *testing.T) {
	list := []config.Caster{{ID: "bg"}, {ID: "active"}, {ID: "manual", Quality: "medium"}, {ID: "next", Quality: "high"}}
	for i, c := range list {
		if priority(c, "active", "next") != i {
			t.Fatal(c)
		}
	}
	s := &Session{}
	s.SetQuality("low")
	if s.target(list[0]) != 0 || s.target(list[2]) != 1 {
		t.Fatal("wrong requested level")
	}
}
func TestLiveQualitySwitch(t *testing.T) {
	raw := os.Getenv("INTERCUT_QUALITY_ROOM")
	if raw == "" {
		t.Skip("requires a live room and INTERCUT_STREAMLINK")
	}
	in, err := platform.ParseInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := New(t.Context(), Options{Settings: config.Default().Settings, FFmpeg: "ffmpeg", Resolver: platform.Chain{ForCapture: true, Layers: []platform.StreamResolver{platform.CLI(os.Getenv("INTERCUT_STREAMLINK"), "streamlink")}}})
	defer func() { s.Close(); <-s.Done() }()
	c := config.Caster{ID: "test", RoomID: in.Room.RoomID, Platform: in.Room.Platform, URL: raw, Enabled: true}
	sequence := []string{"high", "medium", "low", "high"}
	if os.Getenv("INTERCUT_QUALITY_PAIR") == "1" {
		// Two independent connections to the same programme supply a known
		// audio reference for testing an on-air replacement under delay.
		c.IsOfficial = true
		other := c
		other.IsOfficial = false
		other.ID = "z"
		other.Quality = "low"
		s.SetDelay(12)
		s.SetSources([]config.Caster{c, other})
		sequence = sequence[:2]
	} else {
		s.SetSources([]config.Caster{c})
	}
	var delivered int64
	var start time.Time
	for _, q := range sequence {
		s.SetQuality(q)
		deadline := time.After(65 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatal("no output", q, s.Status()[0].Detail)
			case block := <-s.PCM():
				if start.IsZero() {
					start = time.Now()
				}
				delivered += int64(len(block) / 2)
				position := time.Duration(delivered) * time.Second / 48000
				time.Sleep(time.Until(start.Add(position)))
				p, ok := s.Picture(position)
				if !ok || p.LateMS > 100 {
					continue
				}
				st := s.Status()[0]
				if st.Quality != q || st.Format.Height == 0 {
					continue
				}
				s.presentMu.Lock()
				latest := s.scenes[0]
				s.presentMu.Unlock()
				if latest.slot.source != s.snapshot()[0] || latest.start > delivered {
					continue
				}
				if p.Frame.Image.Width != st.Format.Width || p.Frame.Image.Height != st.Format.Height {
					t.Fatal("incorrect dimensions")
				}
				if len(sequence) == 2 && s.AppliedDelay() != 12 {
					t.Fatal("lost delay")
				}
				t.Log(q, st.Format, st.Kbps, p.LateMS, s.AppliedDelay())
				goto switched
			}
		}
	switched:
	}
}

// Exercise the real reader and scheduler without throttling other applications.
// Inject a single long presentation gap, then allow full recovery in real time.
func TestQualityRecovery(t *testing.T) {
	raw := os.Getenv("INTERCUT_RECOVERY_ROOM")
	if raw == "" {
		t.Skip("requires two renditions of a live room")
	}
	in, err := platform.ParseInput(raw)
	if err != nil {
		t.Fatal(err)
	}
	s := New(t.Context(), Options{Settings: config.Default().Settings, FFmpeg: "ffmpeg", Resolver: platform.Chain{ForCapture: true, Layers: []platform.StreamResolver{platform.CLI(os.Getenv("INTERCUT_STREAMLINK"), "streamlink")}}})
	defer func() { s.Close(); <-s.Done() }()
	c := config.Caster{ID: "active", IsOfficial: true, Quality: "high", RoomID: in.Room.RoomID, Platform: in.Room.Platform, URL: raw, Enabled: true}
	bg := c
	bg.ID = "background"
	bg.Quality = ""
	bg.IsOfficial = false
	s.SetDelay(12)
	s.SetSources([]config.Caster{c, bg})
	var delivered int64
	var start, lowered time.Time
	deadline := time.After(155 * time.Second)
	injected := false
	for {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for restoration")
		case block := <-s.PCM():
			if start.IsZero() {
				start = time.Now()
			}
			delivered += int64(len(block) / 2)
			at := time.Duration(delivered) * time.Second / 48000
			time.Sleep(time.Until(start.Add(at)))
			p, ok := s.Picture(at)
			if !ok || p.LateMS > 100 {
				continue
			}
			if !injected {
				s.lastPresent.Store(s.elapsed(1000) - 1200)
				s.RecordPresentation(p, delivered)
				injected = true
				t.Log("injected", p.Source, s.Status()[1].Format)
			}
			current := s.Status()
			if current[0].Quality != "high" || s.AppliedDelay() != 12 {
				t.Fatal("on-air quality or delay changed")
			}
			if lowered.IsZero() && current[1].Quality == "medium" {
				lowered = time.Now()
				t.Log("background reduced", current[1].Format)
			} else if !lowered.IsZero() && current[1].Quality == "high" {
				if time.Since(lowered) < 59*time.Second {
					t.Fatal("premature restoration")
				}
				t.Log("restored", current[1].Format, time.Since(lowered))
				return
			}
		}
	}
}
