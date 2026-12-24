package sfx

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
)

type fakePlayer struct {
	kinds []Kind
	ok    bool
}

func (f *fakePlayer) Play(k Kind) bool {
	f.kinds = append(f.kinds, k)
	return f.ok
}

func TestEmbeddedCuesAre48kMonoPCM16(t *testing.T) {
	for _, k := range []Kind{Tick, Confirm, Fold} {
		data := asset(k)
		if len(data) < 44 {
			t.Fatalf("%s: embedded cue missing", k)
		}
		dec, name, err := audio.NewDecoder(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if name != "wav" || dec.SampleRate() != 48000 || dec.Channels() != 1 || dec.Len() <= 0 {
			t.Fatalf("%s: name=%s rate=%d ch=%d frames=%d", k, name, dec.SampleRate(), dec.Channels(), dec.Len())
		}
		if dur := time.Duration(dec.Len()) * time.Second / 48000; dur <= 0 || dur > time.Second {
			t.Fatalf("%s: unexpected cue duration %v", k, dur)
		}
	}
}

func TestControllerRespectsGateThrottleAndFakePlayer(t *testing.T) {
	enabled, muted := true, false
	now := time.Unix(100, 0)
	c := New(Gate{Enabled: func() bool { return enabled }, Muted: func() bool { return muted }})
	c.now = func() time.Time { return now }
	c.testing = func() bool { return true } // real player stays silent in tests
	real := New(Gate{})
	if real.Play(Tick) {
		t.Fatal("real player must stay silent in tests")
	}
	fake := &fakePlayer{ok: true}
	c.SetPlayer(fake)

	if !c.Play(Tick) || len(fake.kinds) != 1 || fake.kinds[0] != Tick {
		t.Fatalf("tick not dispatched: %v", fake.kinds)
	}
	// Within the throttle window a second cue is dropped.
	if c.Play(Tick) || len(fake.kinds) != 1 {
		t.Fatalf("throttle failed: %v", fake.kinds)
	}
	now = now.Add(60 * time.Millisecond)
	if !c.Play(Fold) || len(fake.kinds) != 2 || fake.kinds[1] != Fold {
		t.Fatalf("fold not dispatched: %v", fake.kinds)
	}
	now = now.Add(60 * time.Millisecond)
	enabled = false
	if c.Play(Confirm) || len(fake.kinds) != 2 {
		t.Fatal("disabled preference still played")
	}
	enabled = true
	muted = true
	if c.Play(Confirm) || len(fake.kinds) != 2 {
		t.Fatal("muted gate still played")
	}
	muted = false
	fake.ok = false
	now = now.Add(60 * time.Millisecond)
	if c.Play(Confirm) || len(fake.kinds) != 3 {
		t.Fatal("injected player result was not reported")
	}
	if c.Play(Kind("unknown")) {
		t.Fatal("unknown cue accepted")
	}
}
