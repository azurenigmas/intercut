//go:build !(js && wasm)

package main

import (
	"context"
	_ "embed"
	"math"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

//go:embed scan_frame.js
var scanFrame string

//go:embed scan_layout.js
var scanLayout string

// The WebView renders the original login control directly. Only the bounds of
// that control are used by native UI. No QR image or login link is copied.
func (d *desktopAccounts) Scan(k platform.Kind, notify func(shell.ScanState)) (ui.NativeWebView, func(), error) {
	site, ok := accountSites[k]
	if !ok {
		return nil, nil, platform.ErrUnsupportedPlatform
	}
	home := site.home
	if k == platform.Douyin {
		home = "https://www.douyin.com/"
	}
	web, err := d.host().NewWebView(mygo.WebViewOptions{URL: home, Page: mygo.PageOptions{
		Untrusted: true, Session: accountSession(k), PreloadScript: scanFrame, PreloadAllFrames: true, BackgroundThrottling: mygo.ThrottlingOff,
	}})
	if err != nil {
		return nil, nil, err
	}
	page := web.Page()
	page.SetAudioMuted(true)
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !site.allows(e.URL) {
			e.PreventDefault()
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	go watchScan(ctx, page, k, func(s shell.ScanState) {
		d.update(func() {
			if ctx.Err() == nil {
				notify(s)
			}
		})
	})
	return web, func() { cancel(); web.Destroy() }, nil
}

func scanBounds(value any) (shell.ScanState, bool) {
	r, ok := value.([]any)
	if !ok || len(r) != 4 {
		return shell.ScanState{}, false
	}
	var v [4]float64
	for i, item := range r {
		n, ok := item.(float64)
		if !ok || n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
			return shell.ScanState{}, false
		}
		v[i] = n
	}
	x, y, w, h := v[0], v[1], v[2], v[3]
	if w < 120 || w > 208 || math.Abs(w-h) > 3 || x+w > shell.ScanWidth || y+h > shell.ScanHeight {
		return shell.ScanState{}, false
	}
	return shell.ScanState{X: float32(x), Y: float32(y), Size: float32(w)}, true
}

func watchScan(ctx context.Context, page *mygo.Page, k platform.Kind, notify func(shell.ScanState)) {
	started := time.Now()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	var last, candidate shell.ScanState
	var lastCheck time.Time
	var opened, seen bool
	delay := time.Second
	if k == platform.Douyin {
		delay = 4 * time.Second
	}
	before, _ := accountSaved(k)
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if now.Sub(lastCheck) >= time.Second {
				lastCheck = now
				if saved, err := accountSaved(k); err == nil {
					if saved && !before && seen {
						notify(shell.ScanState{SignedIn: true})
						return
					}
					before = saved
				}
			}
			if now.Sub(started) > 2*time.Minute {
				notify(shell.ScanState{Message: "请刷新二维码"})
				return
			}
			value, _ := page.EvalContext(ctx, scanLayout)
			state, ok := scanBounds(value)
			// The official dialog can slide into place after its image loads.
			// Wait for two matching positions before showing the square.
			if ok && !seen && (math.Abs(float64(state.X-candidate.X))+math.Abs(float64(state.Y-candidate.Y)) > 2 || candidate.Size == 0) {
				candidate = state
				continue
			}
			if ok {
				seen = true
			} else if !seen && !opened && now.Sub(started) > delay {
				result, _ := page.EvalContext(ctx, showLogin)
				opened = result == true
			}
			if !ok && (seen || now.Sub(started) > 25*time.Second) {
				state.Message = "未显示二维码，可刷新或使用网页登录"
			}
			if last != state {
				notify(state)
				last = state
			}
		}
	}
}
