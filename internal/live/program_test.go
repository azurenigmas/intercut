package live

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/align"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/media"
)

func programmeSlot(tb *testing.T, id string) *slot {
	source := &source{}
	source.profile.ID = id
	source.ring = ingest.NewRing(120*time.Second, 4096)
	l := &lane{epoch: indexFixture(tb, source.ring, 0, 1, 2)}
	l.safety.Store(&nativeSpeechView{covered: 30000})
	permit := &admission{lane: l}
	source.admission.Store(permit)
	t := &tracking{permit: permit, lane: l, version: 1, status: align.TrackStatus{State: align.StateLocked}}
	source.track.Store(t)
	audio := ingest.NewPCMBuffer(2, media.LiveRate)
	audio.Add(ingest.PCM{Samples: make([]float32, media.LiveRate*2)})
	v := &slot{source: source, track: t, audio: audio}
	v.videoReady.Store(true)
	v.stop = func() {}
	return v
}

func TestJCutMovesVideoOnContinuousOutputClock(t *testing.T) {
	s := &Session{ctx: t.Context()}
	a, b := programmeSlot(t, "a"), programmeSlot(t, "b")
	p := programme{session: s, active: a, rendered: 48000, cursor: 4800 - media.LiveFade/2,
		master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(12))}
	tr := &transition{source: b.source, track: b.track, slot: b, oldAt: 4800, newAt: 4800, videoAt: 14400, delay: 12, mode: "mpc"}
	if !p.splice(tr) {
		t.Fatal("a verified J-Cut was rejected")
	}
	if len(s.scenes) != 1 || s.scenes[0].start != 48000+media.LiveFade/2+9600 || s.scenes[0].media != 14400 {
		t.Fatalf("wrong video mapping %+v", s.scenes)
	}
	if p.rendered != 48000+media.LiveFade || p.cursor != 4800+media.LiveFade/2 || p.active != b || len(p.retiring) != 1 || p.retiring[0].slot != a {
		t.Fatal("audio seam did not keep the output sample clock")
	}
}

func TestOutageKeepsBackupDecoderWhileItWarms(t *testing.T) {
	a, b := programmeSlot(t, "broken"), programmeSlot(t, "backup")
	a.audio = ingest.NewPCMBuffer(2, media.LiveRate)
	a.source.track.Store(nil)
	b.audio = ingest.NewPCMBuffer(2, media.LiveRate)
	tr := &transition{source: b.source, track: b.track, slot: b, oldAt: 4800, newAt: 4800, videoAt: 4800, delay: 12, mode: "media-gap", opened: time.Now()}
	s := &Session{ctx: t.Context()}
	p := programme{session: s, active: a, next: tr, cursor: 4800 - media.LiveFade/2,
		master: media.NewLiveMaster(media.DefaultLookaheadMasterConfig(), media.Budget(12))}
	if p.mix() || p.next != tr || p.missing != 0 {
		t.Fatal("backup was restarted or silence inserted while its first frame was pending")
	}
	b.audio.Add(ingest.PCM{Samples: make([]float32, media.LiveRate*2)})
	if !p.mix() || p.active != b || p.missing != 0 || p.rendered != media.LiveFade {
		t.Fatal("the healthy source did not fill the outgoing media hole")
	}
}
