//go:build !(js && wasm)

package main

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/azurenigmas/intercut/internal/ui/shell"
	"github.com/egoist/mygo"
)

type accountSite struct {
	home, domain string
	markers      []string
}

var accountSites = map[platform.Kind]accountSite{
	// Huya sets udb_passdata before a guest even sees the QR code.
	platform.Huya:     {"https://www.huya.com/", "huya.com", []string{"udb_biztoken", "udb_passport", "yyuid", "udb_uid"}},
	platform.Douyu:    {"https://www.douyu.com/", "douyu.com", []string{"acf_auth", "acf_ltkid", "acf_username"}},
	platform.Douyin:   {"https://live.douyin.com/", "douyin.com", []string{"sessionid", "sessionid_ss", "sid_guard"}},
	platform.Bilibili: {"https://live.bilibili.com/", "bilibili.com", []string{"SESSDATA"}},
}

func (site accountSite) allows(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" || site.domain == "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == site.domain || strings.HasSuffix(host, "."+site.domain)
}

func accountSession(k platform.Kind) *mygo.Session {
	return mygo.NewSession("intercut.platform." + string(k))
}

// Local hints only. The website decides if its session is still valid.
func (site accountSite) saved(cookies []mygo.Cookie, now time.Time) bool {
	for _, c := range cookies {
		if slices.Contains(site.markers, c.Name) && c.Value != "" && c.Value != "0" && (c.Expires.IsZero() || c.Expires.After(now)) {
			return true
		}
	}
	return false
}

func accountSaved(k platform.Kind) (bool, error) {
	site, ok := accountSites[k]
	if !ok {
		return false, platform.ErrUnsupportedPlatform
	}
	cookies, err := accountSession(k).Cookies.List(mygo.CookieFilter{URL: site.home})
	return site.saved(cookies, time.Now()), err
}

type desktopAccounts struct {
	host     func() *mygo.Window
	update   func(func())
	windows  map[platform.Kind]*mygo.Window
	clearing map[platform.Kind]bool
}

// Open the site's own sign-in control once, only on an explicit user action.
// If the site changes its layout, leave the official page open for manual use.
const showLogin = `
const selectors = {
 "www.huya.com": 'a[class*="LoginHd"]',
 "www.douyu.com": '.UnLogin-content a',
 "live.douyin.com": 'button',
 "www.douyin.com": 'button, [data-e2e="top-login-button"], .login-button',
 "live.bilibili.com": '.header-login-entry'
};
const selector = selectors[location.hostname];
if (!selector || location.protocol !== "https:" || location.pathname !== "/") return false;
const entry = Array.from(document.querySelectorAll(selector)).find(el =>
 el.textContent.trim() === "登录" && (location.hostname === "www.douyu.com" || el.getBoundingClientRect().width > 0));
if (!entry) return false;
entry.click();
return true;`

func openLoginControl(ctx context.Context, page *mygo.Page) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	tick := time.NewTicker(400 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if clicked, _ := page.EvalContext(ctx, showLogin); clicked == true {
				return
			}
		}
	}
}

func (d *desktopAccounts) Run(k platform.Kind, a shell.AccountAction, done func(bool, error)) {
	site, ok := accountSites[k]
	if !ok {
		done(false, platform.ErrUnsupportedPlatform)
		return
	}
	if d.windows == nil {
		d.windows = make(map[platform.Kind]*mygo.Window)
		d.clearing = make(map[platform.Kind]bool)
	}
	if d.clearing[k] {
		done(false, errors.New("正在清除登录信息"))
		return
	}
	if w := d.windows[k]; w != nil && a != shell.CheckAccount {
		w.Restore()
		w.Focus()
		done(false, shell.ErrLoginWindowOpen)
		return
	}
	check := func() {
		go func() {
			saved, err := accountSaved(k)
			d.update(func() { done(saved, err) })
		}()
	}
	open := func() {
		w := mygo.NewWindow(mygo.WindowOptions{Title: "Intercut · " + site.domain, Width: 1080, Height: 740, URL: site.home,
			Page: mygo.PageOptions{Session: accountSession(k), Untrusted: true}})
		if w == nil {
			done(false, errors.New("无法打开登录窗口"))
			return
		}
		d.windows[k] = w
		page := w.Page()
		page.SetAudioMuted(true)
		page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if !site.allows(e.URL) {
				e.PreventDefault()
			}
		})
		page.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })
		ctx, cancel := context.WithCancel(context.Background())
		w.OnClosed(func() { cancel(); delete(d.windows, k); check() })
		go openLoginControl(ctx, page)
	}
	switch a {
	case shell.CheckAccount:
		check()
	case shell.LoginAccount:
		open()
	case shell.LogoutAccount, shell.SwitchAccount:
		d.clearing[k] = true
		go func() {
			err := accountSession(k).ClearData(mygo.SiteDataAll)
			d.update(func() {
				delete(d.clearing, k)
				if err != nil {
					done(false, err)
					return
				}
				if a == shell.SwitchAccount {
					open()
					return
				}
				done(false, nil)
			})
		}()
	}
}
