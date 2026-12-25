//go:build !(js && wasm)

package main

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo"
)

func webResolve(ctx context.Context, in platform.Input) (platform.Stream, error) {
	return resolveWithSession(ctx, in, mygo.NewEphemeralSession())
}

func accountResolve(ctx context.Context, in platform.Input) (platform.Stream, error) {
	k := in.Room.Platform
	if !accountSites[k].allows(in.Room.CanonicalURL) {
		return platform.Stream{}, platform.ErrNoStream
	}
	saved, err := accountSaved(k)
	if err != nil || !saved || ctx.Err() != nil {
		return platform.Stream{}, platform.ErrNoStream
	}
	switch k {
	case platform.Bilibili:
		cookies, err := accountSession(k).Cookies.List(mygo.CookieFilter{URL: "https://api.live.bilibili.com/"})
		if err == nil {
			for _, cookie := range cookies {
				if cookie.Name == "SESSDATA" && cookie.Value != "" {
					return platform.BilibiliPlayInfo(ctx, in, &http.Cookie{Name: cookie.Name, Value: cookie.Value})
				}
			}
		}
		return platform.Stream{}, platform.ErrNoStream
	case platform.Huya:
		if cookies, err := accountSession(k).Cookies.List(mygo.CookieFilter{URL: "https://www.huya.com/"}); err == nil {
			var scoped []*http.Cookie
			for _, cookie := range cookies {
				if (cookie.Name == "udb_uid" || cookie.Name == "yyuid") && cookie.Value != "" {
					scoped = append(scoped, &http.Cookie{Name: cookie.Name, Value: cookie.Value})
				}
			}
			if len(scoped) > 0 {
				if s, err := platform.HuyaPlayInfo(ctx, in, scoped); err == nil {
					return s, nil
				}
			}
		}
	case platform.Douyu:
		if cookies, err := accountSession(k).Cookies.List(mygo.CookieFilter{URL: "https://www.douyu.com/"}); err == nil {
			var scoped []*http.Cookie
			for _, cookie := range cookies {
				if (cookie.Name == "acf_auth" || cookie.Name == "dy_did") && cookie.Value != "" {
					scoped = append(scoped, &http.Cookie{Name: cookie.Name, Value: cookie.Value})
				}
			}
			if len(scoped) > 0 {
				if s, err := platform.DouyuPlayInfo(ctx, in, scoped); err == nil {
					return s, nil
				}
			}
		}
	}
	return resolveWithSession(ctx, in, accountSession(k))
}

func resolveWithSession(ctx context.Context, in platform.Input, session *mygo.Session) (platform.Stream, error) {
	window := mygo.NewWindow(mygo.WindowOptions{URL: in.Room.CanonicalURL, Hidden: true,
		Page: mygo.PageOptions{Untrusted: true, Session: session, BackgroundThrottling: mygo.ThrottlingOff}})
	if window == nil {
		return platform.Stream{}, platform.ErrNoStream
	}
	defer window.Close()
	page := window.Page()
	page.SetAudioMuted(true)
	tick := time.NewTicker(300 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return platform.Stream{}, ctx.Err()
		case <-tick.C:
			value, err := page.EvalContext(ctx, `return [
				...Array.from(document.querySelectorAll('video,video source'), v => v.currentSrc || v.src),
				...performance.getEntriesByType('resource').map(r => r.name)
			].find(s => typeof s === 'string' && /^https?:\/\//i.test(s) && /\.(m3u8|flv)(\?|$)/i.test(s)) || ""`)
			address, _ := value.(string)
			uri, uriErr := url.Parse(address)
			if err != nil || uriErr != nil || uri.Hostname() == "" || uri.User != nil || (uri.Scheme != "https" && uri.Scheme != "http") {
				continue
			}
			headers := http.Header{"Referer": {in.Room.CanonicalURL}, "User-Agent": {page.UserAgent()}}
			// Only the page uses the login profile. Never put account cookies
			// on FFmpeg's command line or forward them across CDN redirects.
			if session.IsEphemeral() {
				if cookies, err := session.Cookies.List(mygo.CookieFilter{URL: uri.String()}); err == nil {
					req := http.Request{Header: headers}
					for _, cookie := range cookies {
						req.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
					}
				}
			}
			return platform.Stream{Address: address, Headers: headers, Resolver: "webview2"}, nil
		}
	}
}

// Explicit configuration, including an empty value, takes precedence over the
// optional portable resolver shipped alongside Intercut.exe.
func streamlinkPath() string {
	if path, ok := os.LookupEnv("INTERCUT_STREAMLINK"); ok {
		return path
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	path := filepath.Join(filepath.Dir(exe), "data", "sidecar", "streamlink", "bin", "streamlink.exe")
	if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
		return path
	}
	return ""
}

func roomResolver(ffprobe string) platform.Chain {
	chain := guestResolver(ffprobe)
	// The same Bilibili room served 480p30 to guests and 1080p60 to a
	// signed-in viewer. For other platforms prefer the rendition catalogue.
	chain.Layers = append([]platform.StreamResolver{platform.ResolverFunc(func(ctx context.Context, in platform.Input) (platform.Stream, error) {
		if in.Room.Platform != platform.Bilibili {
			return platform.Stream{}, platform.ErrNoStream
		}
		return accountResolve(ctx, in)
	})}, chain.Layers...)
	chain.Layers = append(chain.Layers, platform.ResolverFunc(func(ctx context.Context, in platform.Input) (platform.Stream, error) {
		if in.Room.Platform == platform.Bilibili {
			return platform.Stream{}, platform.ErrNoStream
		}
		return accountResolve(ctx, in)
	}), platform.ResolverFunc(webResolve))
	return chain
}
func guestResolver(ffprobe string) platform.Chain {
	return platform.Chain{Timeout: 12 * time.Second, ForCapture: true,
		Layers: []platform.StreamResolver{
			platform.ResolverFunc(func(ctx context.Context, in platform.Input) (platform.Stream, error) {
				switch in.Room.Platform {
				case platform.Bilibili:
					return platform.BilibiliPlayInfo(ctx, in, nil)
				case platform.Huya:
					return platform.HuyaPlayInfo(ctx, in, nil)
				case platform.Douyu:
					return platform.DouyuPlayInfo(ctx, in, nil)
				default:
					return platform.Stream{}, platform.ErrNoStream
				}
			}),
			platform.ResolverFunc(func(ctx context.Context, in platform.Input) (platform.Stream, error) {
				if in.Room.Platform == platform.Bilibili {
					return platform.Stream{}, platform.ErrNoStream
				}
				return platform.CLI(streamlinkPath(), "streamlink").Resolve(ctx, in)
			}),
			platform.ResolverFunc(platform.PublicHTML),
			platform.CLI(os.Getenv("INTERCUT_YTDLP"), "yt-dlp"),
		},
		Probe: platform.Probe(ffprobe),
	}
}

func runRoomCheck(raw string, compare bool) error {
	input, err := platform.ParseInput(raw)
	if err != nil {
		return err
	}
	if input.Room.RoomID == "" {
		return platform.ErrUnsupportedPlatform
	}
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return err
	}
	out := make(chan error, 1)
	mygo.App.WhenReady(func() {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			chain := roomResolver(ffprobe)
			if compare {
				out <- compareLogin(ctx, input, guestResolver(ffprobe))
				mygo.App.Quit()
				return
			}
			chain.ForCapture = false
			s, err := chain.Resolve(ctx, input)
			if err == nil {
				fmt.Printf("%s %s\n", input.Room.CanonicalURL, s.Resolver)
			}
			out <- err
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	select {
	case err := <-out:
		return err
	default:
		return platform.ErrNoStream
	}
}
