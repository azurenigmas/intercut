package platform

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// Presence describes a public room, independent of decoder and alignment health.
type Presence uint8

const (
	Unknown Presence = iota
	Checking
	Online
	Offline
)

func CheckRoom(ctx context.Context, source Source) Presence {
	room, err := ParseRoom(source.CanonicalURL)
	if err != nil || room.Platform != source.Platform || room.RoomID != source.RoomID {
		return Unknown
	}
	addr := room.CanonicalURL
	switch room.Platform {
	case Bilibili:
		addr = "https://api.live.bilibili.com/room/v1/Room/room_init?id=" + room.RoomID
	case Douyu:
		addr = "https://www.douyu.com/betard/" + room.RoomID
	}
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return Unknown
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", room.CanonicalURL)
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return Unknown
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Unknown
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Unknown
	}
	return roomPresence(room.Platform, string(b))
}

var douyinState = regexp.MustCompile(`"roomStore"\s*:\s*\{\s*"roomInfo"\s*:\s*\{\s*"room"\s*:\s*\{[^{}]{0,512}?"status"\s*:\s*"?([24])"?\s*[,}]`)

func roomPresence(kind Kind, body string) Presence {
	switch kind {
	case Bilibili:
		var v struct {
			Code *int
			Data struct {
				Status *int `json:"live_status"`
			}
		}
		if json.Unmarshal([]byte(body), &v) == nil && v.Code != nil && *v.Code == 0 && v.Data.Status != nil {
			switch *v.Data.Status {
			case 1:
				return Online
			case 0, 2:
				return Offline
			}
		}
	case Douyu:
		var v struct {
			Room struct {
				Status json.Number `json:"show_status"`
			}
		}
		if json.Unmarshal([]byte(body), &v) == nil {
			switch v.Room.Status.String() {
			case "1":
				return Online
			case "2":
				return Offline
			}
		}
	case Huya:
		if _, s, ok := strings.Cut(body, "TT_ROOM_DATA"); ok {
			_, s, ok = strings.Cut(s, "=")
			var v struct{ IsOn *bool }
			if ok && json.NewDecoder(strings.NewReader(s)).Decode(&v) == nil && v.IsOn != nil {
				if *v.IsOn {
					return Online
				}
				return Offline
			}
		}
	case Douyin:
		normalized := strings.ReplaceAll(body, `\"`, `"`)
		if m := douyinState.FindStringSubmatch(normalized); len(m) > 1 {
			if m[1] == "2" {
				return Online
			}
			return Offline
		}
	}
	return Unknown
}
