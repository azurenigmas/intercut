package platform

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestRoomInputsFromShareText(t *testing.T) {
	raw := "赛事 https://www.huya.com/660000，官方 https://www.douyu.com/topic/KPL?rid=99999。 " +
		"复制https://live.douyin.com/80017709309快来看；B站（https://live.bilibili.com/blanc/6?from=share） " +
		"https://www.douyin.com/video/1 https://www.bilibili.com/video/BV1 https://www.huya.com/video/123 " +
		"https://www.douyu.com/directory/game/wzry https://live.douyin.com/search https://b23.tv/x"
	want := []string{
		"https://www.huya.com/660000",
		"https://www.douyu.com/99999",
		"https://live.douyin.com/80017709309",
		"https://live.bilibili.com/6",
	}
	got := RoomInputs(raw)
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, input := range got {
		if input.Room.CanonicalURL != want[i] {
			t.Fatalf("room %d: got %s, want %s", i, input.Room.CanonicalURL, want[i])
		}
	}
}

type importTransport func(*http.Request) (*http.Response, error)

func (f importTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestManualShortLinksOnlyFollowPlatformShorteners(t *testing.T) {
	redirects := map[string]string{
		"https://b23.tv/live":        "https://live.bilibili.com/6?from=share",
		"https://v.douyin.com/alias": "https://v.douyin.com/live",
		"https://v.douyin.com/live":  "https://live.douyin.com/80017709309",
		"https://b23.tv/video":       "https://www.bilibili.com/video/BV123",
		"https://b23.tv/loopback":    "http://127.0.0.1/secret",
	}
	client := &http.Client{
		CheckRedirect: shareRedirect,
		Transport: importTransport(func(req *http.Request) (*http.Response, error) {
			loc, ok := redirects[req.URL.String()]
			if !ok {
				t.Fatalf("unexpected request beyond the short-link hosts: %s", req.URL)
			}
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     http.Header{"Location": {loc}},
				Body:       io.NopCloser(strings.NewReader("")),
				Request:    req,
			}, nil
		}),
	}
	raw := "https://b23.tv/live https://v.douyin.com/alias https://b23.tv/video https://b23.tv/loopback"
	if found := RoomInputs(raw); len(found) != 0 {
		t.Fatalf("passive parser returned a short link: %+v", found)
	}
	found := importInputs(context.Background(), client, raw)
	if len(found) != 2 || found[0].Room.RoomID != "6" || found[1].Room.RoomID != "80017709309" {
		t.Fatalf("manual short-link expansion: %+v", found)
	}
}
