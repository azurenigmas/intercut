package platform

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDouyuFLVOpenedOnceForPlayback(t *testing.T) {
	in, _ := ParseInput("https://www.douyu.com/36252")
	var probes int
	layer := func(name string) StreamResolver {
		return ResolverFunc(func(context.Context, Input) (Stream, error) {
			return Stream{Address: "https://cdn.example/live.flv?x=1", Resolver: name}, nil
		})
	}
	c := Chain{ForCapture: true, Layers: []StreamResolver{layer("streamlink"), layer("webview2")}, Probe: func(context.Context, Stream) error { probes++; return nil }}
	if s, err := c.Resolve(t.Context(), in); err != nil || s.Resolver != "streamlink" || probes != 0 {
		t.Fatal(s, err, probes)
	}
	in.FailedResolver = "streamlink"
	if s, err := c.Resolve(t.Context(), in); err != nil || s.Resolver != "webview2" || probes != 1 {
		t.Fatal(s, err, probes)
	}
	in.FailedResolver = ""
	c.ForCapture = false
	if _, err := c.Resolve(t.Context(), in); err != nil || probes != 2 {
		t.Fatal(err, probes)
	}
	c.ForCapture = true
	in.Room.Platform = Huya
	if _, err := c.Resolve(t.Context(), in); err != nil || probes != 3 {
		t.Fatal(err, probes)
	}
}

func TestResolverTriesLayersInOrderAndProbes(t *testing.T) {
	var calls []string
	layer := func(name string) StreamResolver {
		return ResolverFunc(func(_ context.Context, _ Input) (Stream, error) {
			calls = append(calls, name)
			return Stream{Address: name}, nil
		})
	}
	c := Chain{Layers: []StreamResolver{layer("go"), layer("cli"), layer("web")}, Probe: func(_ context.Context, s Stream) error {
		if s.Address == "go" {
			return ErrNoStream
		}
		return nil
	}}
	in, err := ParseInput("https://www.huya.com/660000")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := c.Resolve(t.Context(), in)
	if err != nil || stream.Address != "cli" || !slices.Equal(calls, []string{"go", "cli"}) {
		t.Fatalf("%+v %v %v", stream, err, calls)
	}
}

func TestResolverDirectFileTimeoutAndExclusion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.mp4")
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	in, err := ParseInput(path)
	if err != nil || !in.File {
		t.Fatalf("%+v %v", in, err)
	}
	c := Chain{Timeout: 10 * time.Millisecond, Probe: func(ctx context.Context, _ Stream) error {
		<-ctx.Done()
		return ctx.Err()
	}}
	if _, err := c.Resolve(t.Context(), in); !errors.Is(err, ErrNoStream) {
		t.Fatal(err)
	}
	if _, err := ParseInput("https://xhslink.com/abc.m3u8"); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatal(err)
	}
}

// Public rooms are mutable. Supply currently streaming rooms when running
// the network smoke; the default suite stays independent of the platforms.
func TestPublicLiveRooms(t *testing.T) {
	rooms := strings.Fields(os.Getenv("INTERCUT_LIVE_ROOMS"))
	if len(rooms) == 0 {
		t.Skip("set INTERCUT_LIVE_ROOMS to public room URLs")
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	for _, room := range rooms {
		in, err := ParseInput(room)
		if err != nil || in.Room.RoomID == "" {
			t.Fatalf("invalid room %q (%v)", room, err)
		}
		t.Run(string(in.Room.Platform), func(t *testing.T) {
			t.Parallel()
			c := Chain{Timeout: 15 * time.Second, Probe: Probe(ffprobe),
				Layers: []StreamResolver{ResolverFunc(PublicPage),
					CLI(os.Getenv("INTERCUT_YTDLP"), "yt-dlp"),
					CLI(os.Getenv("INTERCUT_STREAMLINK"), "streamlink"),
				}}
			s, err := c.Resolve(t.Context(), in)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("verified %s through %s", in.Room.CanonicalURL, s.Resolver)
		})
	}
}

func TestParseInputsReadsMultipleRooms(t *testing.T) {
	p := ParseInputs("虎牙 https://www.huya.com/660002 斗鱼 https://www.douyu.com/998\nhttps://xhslink.com/abc")
	if len(p) != 2 || p[0].Room.Platform != Huya || p[1].Room.Platform != Douyu {
		t.Fatal(p)
	}
}

func TestBilibiliPlayInfoProbesAlternativeCDNBeforeLeavingGoResolver(t *testing.T) {
	payload := `{"code":0,"data":{"live_status":1,"playurl_info":{"playurl":{"stream":[
		{"protocol_name":"http_hls","format":[{"format_name":"fmp4","codec":[{"codec_name":"avc",
			"base_url":"/fallback.m3u8","url_info":[{"host":"https://hls.example","extra":"?token=hls"}]}]}]},
		{"protocol_name":"http_stream","format":[{"format_name":"flv","codec":[{"codec_name":"avc",
			"base_url":"/room.flv","url_info":[{"host":"https://bad.example","extra":"?token=first"},
			{"host":"https://good.example","extra":"?token=second"}]}]}]}
	]}}}}`
	var tried []string
	c := Chain{Layers: []StreamResolver{ResolverFunc(func(context.Context, Input) (Stream, error) {
		return parseBilibiliPlayInfo(strings.NewReader(payload))
	})}, Probe: func(_ context.Context, s Stream) error {
		tried = append(tried, s.Address)
		if s.Address != "https://good.example/room.flv?token=second" {
			return ErrNoStream
		}
		return nil
	}}
	s, err := c.Resolve(t.Context(), Input{})
	if err != nil || s.Resolver != "go-bilibili" || s.Headers.Get("Referer") != "https://live.bilibili.com/" ||
		len(tried) != 2 || tried[0] != "https://bad.example/room.flv?token=first" || s.Address != tried[1] {
		t.Fatalf("resolved %+v after %v: %v", s, tried, err)
	}
	c.Probe = func(_ context.Context, s Stream) error {
		if strings.Contains(s.Address, "fallback.m3u8") {
			return nil
		}
		return ErrNoStream
	}
	s, err = c.Resolve(t.Context(), Input{})
	if err != nil || s.Address != "https://hls.example/fallback.m3u8?token=hls" {
		t.Fatalf("HLS input fallback failed: %+v, %v", s, err)
	}
	if _, err := parseBilibiliPlayInfo(strings.NewReader(`{"code":0,"data":{"live_status":0}}`)); !errors.Is(err, ErrNoStream) {
		t.Fatal(err)
	}
}

func TestUnsupportedRoomsAndHigherQualityFallback(t *testing.T) {
	for _, url := range []string{"https://www.bilibili.com/12345", "https://www.twitch.tv/kpl", "https://www.xiaohongshu.com/live"} {
		if _, err := ParseInput(url); !errors.Is(err, ErrUnsupportedPlatform) {
			t.Errorf("%s: %v", url, err)
		}
	}
	if input, err := ParseInput("https://media.example/playlist.m3u8"); err != nil || input.Address == "" {
		t.Fatal(input, err)
	}
	hi := ResolverFunc(func(context.Context, Input) (Stream, error) { return Stream{Address: "1080"}, nil })
	lo := ResolverFunc(func(context.Context, Input) (Stream, error) { return Stream{Address: "480"}, nil })
	probe := func(_ context.Context, s Stream) error {
		if s.Address == "1080" {
			return errAbovePreferredHeight
		}
		return nil
	}
	in := Input{LowBandwidth: true}
	if got, err := (Chain{Layers: []StreamResolver{hi, lo}, Probe: probe}).Resolve(t.Context(), in); err != nil || got.Address != "480" {
		t.Fatal(got, err)
	}
	if got, err := (Chain{Layers: []StreamResolver{hi}, Probe: probe}).Resolve(t.Context(), in); err != nil || got.Address != "1080" {
		t.Fatal(got, err)
	}
}

func TestHuyaStreamlinkAlternates(t *testing.T) {
	data := []byte(`{"streams":{"best":{"url":"https://a.huya.com/main.flv"},"a_source":{"url":"https://a.huya.com/main.flv"},"b_source":{"url":"https://b.huya.com/main.flv"},"c_source":{"url":"https://bad.example/main.flv"},"worst":{"url":"https://a.huya.com/low.flv"}}}`)
	s, err := huyaStreams(data, Input{})
	if err != nil || s.Address != "https://a.huya.com/main.flv" || !slices.Equal(s.alternates, []string{"https://b.huya.com/main.flv"}) {
		t.Fatal(s, err)
	}
	s, err = huyaStreams(data, Input{LowBandwidth: true})
	if err != nil || s.Address != "https://a.huya.com/low.flv" {
		t.Fatal(s, err)
	}
}

func TestHuyaCaptureRenditionRotation(t *testing.T) {
	data := []byte(`{"streams":{"best":{"url":"https://a.huya.com/main.flv","headers":{"Origin":"https://www.huya.com","Cookie":"private","User-Agent":"agent"}},"a_source":{"url":"https://a.huya.com/main.flv"},"b_source":{"url":"https://b.huya.com/source.flv","headers":{"User-Agent":"backup"}},"a_2000k":{"url":"https://a.huya.com/mid.flv"},"worst":{"url":"https://a.huya.com/low.flv"}}}`)
	in, _ := ParseInput("https://www.huya.com/660002")
	c := Chain{ForCapture: true, Layers: []StreamResolver{ResolverFunc(func(_ context.Context, i Input) (Stream, error) { return huyaStreams(data, i) })}, Probe: func(context.Context, Stream) error { t.Fatal("opened capture twice"); return nil }}
	for _, tc := range []struct {
		q        string
		retry    int
		path, ua string
	}{{"high", 0, "main.flv", "agent"}, {"high", 1, "source.flv", "backup"}, {"medium", 0, "mid.flv", browserUA}, {"low", 0, "low.flv", browserUA}} {
		in.Quality = tc.q
		in.Retry = tc.retry
		s, err := c.Resolve(t.Context(), in)
		if err != nil || !strings.HasSuffix(s.Address, tc.path) || s.Headers.Get("User-Agent") != tc.ua || s.Headers.Get("Cookie") != "" {
			t.Fatal(tc, err)
		}
	}
}
