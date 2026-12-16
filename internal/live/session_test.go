package live

import (
	"context"
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/config"
	"github.com/azurenigmas/intercut/internal/platform"
)

func TestSetSourcesReplacesRoomUnderStableID(t *testing.T) {
	type attempt struct {
		room string
		ctx  context.Context
	}
	attempts := make(chan attempt, 3)
	s := New(t.Context(), Options{Resolver: platform.ResolverFunc(func(ctx context.Context, input platform.Input) (platform.Stream, error) {
		attempts <- attempt{input.Room.RoomID, ctx}
		<-ctx.Done()
		return platform.Stream{}, ctx.Err()
	})})
	t.Cleanup(func() {
		s.Close()
		<-s.Done()
	})
	await := func() attempt {
		t.Helper()
		select {
		case a := <-attempts:
			return a
		case <-time.After(2 * time.Second):
			t.Fatal("resolver was not started")
			return attempt{}
		}
	}
	caster := config.Caster{ID: "caster", URL: "https://www.huya.com/100", Enabled: true}
	s.SetSources([]config.Caster{caster})
	first := await()
	old := s.snapshot()[0]
	caster.Preference = config.More
	s.SetSources([]config.Caster{caster})
	if s.snapshot()[0] != old || old.meta().Preference != config.More || first.ctx.Err() != nil {
		t.Fatal("editing preferences restarted the source")
	}
	caster.URL = "https://www.huya.com/200"
	s.SetSources([]config.Caster{caster})
	second := await()
	if first.room != "100" || second.room != "200" || !old.retired.Load() || first.ctx.Err() == nil || s.snapshot()[0] == old {
		t.Fatalf("replacement did not retire the old input: %v, %v", first.room, second.room)
	}
	s.SetSources(nil)
	if len(s.snapshot()) != 0 || second.ctx.Err() == nil {
		t.Fatal("removal did not cancel the replacement")
	}
}
