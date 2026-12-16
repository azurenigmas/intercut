// Package kpl reads the public domestic calendar used by
// https://pvp.qq.com/matchdata/schedule.html. No room or viewer data is sent.
package kpl

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const endpoint = "https://prod.comp.smoba.qq.com/leaguesite/"

var beijing = time.FixedZone("UTC+8", 8*3600)
var errCalendar = errors.New("incomplete KPL calendar")

type Window string

const (
	Unknown  Window = ""
	Checking Window = "checking"
	Outside  Window = "outside"
	Live     Window = "live"
	Near     Window = "near"
)

type league struct {
	ID    string `json:"league_id"`
	Name  string `json:"league_name"`
	Start string `json:"start_time"`
	End   string `json:"end_time"`
}
type match struct {
	League string `json:"league_id"`
	Status *int   `json:"status"` // missing must not decode as scheduled
	Start  string `json:"start_time"`
	End    string `json:"end_time"`
}
type fixture struct {
	start, end time.Time
	status     int
}

// Re-evaluate boundaries on every observation, including across midnight.
// Only the provider's in-progress flag can enable the layout-only path.
func window(games []fixture, now time.Time) Window {
	result := Outside
	for _, g := range games {
		age := now.Sub(g.start)
		switch g.status {
		case 1:
			if age >= -30*time.Minute && age <= 8*time.Hour {
				return Live
			}
		case 0:
			if age >= -10*time.Minute && age <= 30*time.Minute {
				result = Near
			}
		case 2:
			if !now.Before(g.end) && now.Sub(g.end) <= 10*time.Minute {
				result = Near
			}
		}
	}
	return result
}

func get[T any](ctx context.Context, client *http.Client, path string) ([]T, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errCalendar
	}
	const limit = 2 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	var body struct {
		Code    int `json:"code"`
		Results []T `json:"results"`
	}
	if len(b) > limit || json.Unmarshal(b, &body) != nil || body.Code != 200 || len(body.Results) == 0 {
		return nil, errCalendar
	}
	return body.Results, nil
}

func timestamp(s string) (time.Time, error) {
	return time.ParseInLocation(time.DateTime, s, beijing)
}

// Discover seasons by their dates, including overlapping and cross-year cups.
// A partial response cannot establish that no games are being played.
func calendar(ctx context.Context, client *http.Client, now time.Time) ([]fixture, error) {
	leagues, err := get[league](ctx, client, "leagues/open")
	if err != nil {
		return nil, err
	}
	var games []fixture
	var latest time.Time
	for _, l := range leagues {
		if strings.Contains(l.Name, "测试") {
			continue
		}
		start, e1 := timestamp(l.Start)
		end, e2 := timestamp(l.End)
		if l.ID == "" || l.Name == "" || e1 != nil || e2 != nil || end.Before(start) {
			return nil, errCalendar
		}
		if end.After(latest) {
			latest = end
		}
		if now.Before(start.Add(-30*time.Minute)) || now.After(end.Add(8*time.Hour)) {
			continue
		}
		rows, err := get[match](ctx, client, "matches/open?league_id="+url.QueryEscape(l.ID))
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			at, err := timestamp(r.Start)
			if r.League != l.ID || err != nil || r.Status == nil || *r.Status < 0 || *r.Status > 3 {
				return nil, errCalendar
			}
			if now.Sub(at) > 9*time.Hour || at.Sub(now) > time.Hour {
				continue
			}
			g := fixture{start: at, status: *r.Status}
			if g.status == 2 {
				g.end, err = timestamp(r.End)
				if err != nil || g.end.Before(at) {
					return nil, errCalendar
				}
			}
			games = append(games, g)
		}
	}
	// Avoid a permanent veto when the publisher stops updating this endpoint.
	if now.Sub(latest) > 45*24*time.Hour {
		return nil, errCalendar
	}
	return games, nil
}

// Cache is shared by all rooms in one session. Only resolved live rooms
// request updates. Network I/O is never performed on a decoder thread.
type Cache struct {
	mu             sync.Mutex
	games          []fixture
	retry, expires time.Time
	busy           bool
	client         *http.Client
}

func (c *Cache) Current(ctx context.Context, now time.Time, launch func(func())) Window {
	c.mu.Lock()
	state := Unknown
	if now.Before(c.expires) {
		state = window(c.games, now)
	} else if c.retry.IsZero() {
		state = Checking
	}
	refresh := !c.busy && !now.Before(c.retry) && ctx.Err() == nil
	if refresh {
		c.busy = true
	}
	c.mu.Unlock()
	if refresh {
		launch(func() {
			probe, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			client := c.client
			if client == nil {
				client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			}
			games, err := calendar(probe, client, now)
			c.mu.Lock()
			defer c.mu.Unlock()
			c.busy = false
			c.retry = now.Add(30 * time.Second)
			if err != nil {
				return
			}
			if window(games, now) == Outside && len(games) == 0 {
				c.retry = now.Add(3 * time.Minute)
			}
			c.games = games
			c.expires = c.retry.Add(time.Minute)
		})
	}
	return state
}
