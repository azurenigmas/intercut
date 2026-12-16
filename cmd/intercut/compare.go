//go:build !(js && wasm)

package main

import (
	"context"
	"fmt"
	"github.com/azurenigmas/intercut/internal/ingest"
	"github.com/azurenigmas/intercut/internal/platform"
	"time"
)

// Compare only strict paths. Never substitute a public fallback for an account.
func compareLogin(ctx context.Context, in platform.Input, chain platform.Chain) error {
	saved, err := accountSaved(in.Room.Platform)
	fmt.Printf("room=%s presence=%d account_marker=%t marker_error=%t\n", in.Room.RoomID, platform.CheckRoom(ctx, in.Room), saved, err != nil)

	if in.Room.Platform == platform.Bilibili {
		chain.Layers = chain.Layers[:1]
	}
	if saved && err == nil {
		account := platform.Chain{Layers: []platform.StreamResolver{platform.ResolverFunc(accountResolve)}, Timeout: 10 * time.Second}
		if err := sampleRoom(ctx, "account", in, account); err != nil {
			fmt.Println("account unavailable")
		}
	}
	return sampleRoom(ctx, "guest", in, chain)
}
func sampleRoom(ctx context.Context, label string, in platform.Input, chain platform.Chain) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	start := time.Now()
	stream, err := chain.Resolve(ctx, in)
	if err != nil {
		return platform.ErrNoStream
	}
	ring := ingest.NewRing(time.Minute, ingest.DefaultBytes)
	var format ingest.Format
	capture := ingest.Capture{Ring: ring, FFmpeg: "ffmpeg", Format: func(f ingest.Format) { format = f }}
	done := make(chan error, 1)
	go func() { done <- capture.Run(ctx, stream, func(context.Context, uint64) {}) }()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	var startup, gap time.Duration
	for {
		select {
		case <-done:
			return platform.ErrNoStream
		case <-ticker.C:
			b, ok := ring.Bounds()
			if !ok {
				continue
			}
			if startup == 0 {
				startup = time.Since(start)
			}
			gap = max(gap, time.Since(b.Arrival))
			span := float64(b.End-b.Start) / ingest.Clock
			if span < 10 {
				continue
			}
			cancel()
			<-done
			fmt.Printf("%s %s %dx%d %.2ffps %.0fkb/s %.2fs startup=%s max_age=%s\n", label, stream.Resolver, format.Width, format.Height, format.FPS, float64(b.Bytes)*.008/span, span, startup, gap)
			return nil
		}
	}
}
