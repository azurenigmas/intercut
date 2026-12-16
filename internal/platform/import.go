package platform

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RoomInputs extracts only supported live-room URLs and never performs I/O.
func RoomInputs(text string) []Input {
	var rooms []Input
	for _, raw := range urlPattern.FindAllString(text, -1) {
		if room, err := ParseRoom(raw); err == nil {
			rooms = append(rooms, Input{Room: room})
		}
	}
	return rooms
}

// ImportInputs expands supported share short links after an explicit import.
func ImportInputs(ctx context.Context, text string) []Input {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: shareRedirect}
	return importInputs(ctx, client, text)
}

func shareRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 4 || !shareHost(req.URL) {
		return http.ErrUseLastResponse
	}
	return nil
}

func importInputs(ctx context.Context, client *http.Client, text string) []Input {
	inputs := ParseInputs(text)
	seen := make(map[string]bool)
	for _, raw := range urlPattern.FindAllString(text, -1) {
		raw = strings.TrimRight(raw, ".,);]")
		u, err := url.Parse(raw)
		if err != nil || !shareHost(u) || seen[raw] {
			continue
		}
		seen[raw] = true
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		_ = resp.Body.Close()
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			continue
		}
		target, err := resp.Location()
		if err != nil {
			continue
		}
		room, err := ParseRoom(target.String())
		host := strings.ToLower(u.Hostname())
		if err == nil && (host == "b23.tv" && room.Platform == Bilibili ||
			host == "v.douyin.com" && room.Platform == Douyin) {
			inputs = append(inputs, Input{Room: room})
		}
	}
	return inputs
}

func shareHost(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	return u.Scheme == "https" && u.User == nil && u.Port() == "" && u.Path != "" &&
		(host == "b23.tv" || host == "v.douyin.com")
}
