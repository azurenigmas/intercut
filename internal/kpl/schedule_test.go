package kpl

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func api(t *testing.T, data map[string]string) *http.Client {
	t.Helper()
	return &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		key := strings.TrimPrefix(r.URL.String(), endpoint)
		body, ok := data[key]
		if !ok {
			t.Fatalf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}
}

const seasons = `{"code":200,"results":[
 {"league_id":"old","league_name":"往届","start_time":"2024-01-01 00:00:00","end_time":"2024-02-01 00:00:00"},
 {"league_id":"new","league_name":"跨年杯","start_time":"2030-12-01 00:00:00","end_time":"2030-12-31 23:59:59"},
 {"league_id":"next","league_name":"新赛季","start_time":"2031-01-01 00:00:00","end_time":"2031-02-01 00:00:00"}]}`
const past = `{"code":200,"results":[{"league_id":"new","start_time":"2030-12-31 22:10:00","status":1}]}`
const future = `{"code":200,"results":[{"league_id":"next","start_time":"2031-01-02 18:00:00","status":0}]}`

func TestOverlappingSeasonsAndCache(t *testing.T) {
	now := time.Date(2030, 12, 31, 16, 15, 0, 0, time.UTC)
	data := map[string]string{"leagues/open": seasons, "matches/open?league_id=new": past, "matches/open?league_id=next": future}
	c := Cache{client: api(t, data)}
	var jobs []func()
	launch := func(job func()) { jobs = append(jobs, job) }
	for range 8 {
		if got := c.Current(t.Context(), now, launch); got != Checking {
			t.Fatal(got)
		}
	}
	if len(jobs) != 1 {
		t.Fatal("duplicate refreshes", len(jobs))
	}
	jobs[0]()
	if got := c.Current(t.Context(), now, launch); got != Live || len(jobs) != 1 {
		t.Fatal(got)
	}
	data["matches/open?league_id=next"] = `{"code":200,"results":[]}`
	if got := c.Current(t.Context(), now.Add(31*time.Second), launch); got != Live || len(jobs) != 2 {
		t.Fatal(got)
	}
	jobs[1]()
	if got := c.Current(t.Context(), now.Add(91*time.Second), launch); got != Unknown {
		t.Fatal("expired cache", got)
	}
}

func TestCalendarRejectsPartialAndStale(t *testing.T) {
	now, _ := timestamp("2031-01-01 00:01:00")
	data := map[string]string{"leagues/open": seasons, "matches/open?league_id=new": past, "matches/open?league_id=next": future}
	for _, bad := range []string{"invalid", `{"code":500}`, `{"code":200,"results":[]}`, strings.Replace(future, "next", "other", 1), strings.Replace(future, "status", "lost", 1), strings.Replace(future, "2031", "oops", 1)} {
		data["matches/open?league_id=next"] = bad
		if _, err := calendar(t.Context(), api(t, data), now); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := calendar(t.Context(), api(t, data), now.AddDate(1, 0, 0)); err == nil {
		t.Fatal("obsolete directory")
	}
}

func TestTimeBoundaries(t *testing.T) {
	at, _ := timestamp("2031-01-01 20:00:00")
	for _, tc := range []struct {
		status, minutes int
		want            Window
	}{
		{0, -45, Outside}, {0, -5, Near}, {0, 10, Near}, {1, 170, Live}, {1, 520, Outside}, {2, 125, Near}, {2, 140, Outside}, {3, 0, Outside},
	} {
		g := fixture{start: at, end: at.Add(2 * time.Hour), status: tc.status}
		if got := window([]fixture{g}, at.Add(time.Duration(tc.minutes)*time.Minute)); got != tc.want {
			t.Errorf("%+v got %s", tc, got)
		}
	}
}

func TestTencentSchedule(t *testing.T) {
	if os.Getenv("INTERCUT_RUN_SCHEDULE") != "1" {
		t.Skip("opt-in public schedule check")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	at, _ := timestamp("2026-11-14 22:12:00")
	games, err := calendar(ctx, http.DefaultClient, at)
	if err != nil || window(games, at) != Near {
		t.Fatal(games, err)
	}
	now := time.Now()
	games, err = calendar(ctx, http.DefaultClient, now)
	t.Log(now.In(beijing), window(games, now), err)
	if err != nil {
		t.Fatal(err)
	}
}

func TestCanceledLookupFallsBack(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	c := Cache{client: &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		cancel()
		<-r.Context().Done()
		return nil, r.Context().Err()
	})}}
	now := time.Now()
	if got := c.Current(ctx, now, func(job func()) { job() }); got != Checking {
		t.Fatal(got)
	}
	if got := c.Current(ctx, now.Add(time.Second), func(job func()) { t.Fatal("retry on canceled session") }); got != Unknown {
		t.Fatal(got)
	}
}
