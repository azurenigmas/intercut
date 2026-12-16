package platform

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// Kind identifies a supported live streaming platform.
type Kind string

const (
	Huya     Kind = "huya"
	Douyu    Kind = "douyu"
	Douyin   Kind = "douyin"
	Bilibili Kind = "bilibili"
)

var (
	ErrNoURL               = errors.New("platform: no valid http/https url found")
	ErrUnsupportedPlatform = errors.New("platform: unsupported live platform")
	ErrMissingRoomID       = errors.New("platform: room id not found in url")
)

// Source represents a normalized live room reference.
type Source struct {
	Platform     Kind   `json:"platform"`
	RoomID       string `json:"room_id"`
	CanonicalURL string `json:"canonical_url"`
	RawURL       string `json:"raw_url"`
}

var urlPattern = regexp.MustCompile(`(?i)https?://[a-z0-9._~:/?#\[\]@!$&()*+,;=%-]+`)

// Douyin also publishes live web IDs with a letter prefix, e.g. k1264861020.
var douyinAlias = regexp.MustCompile("^[A-Za-z]{1,16}[0-9]{5,19}$")
var roomName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// ExtractURL returns the first HTTP/HTTPS URL inside arbitrary dropped or copied text.
func ExtractURL(input string) (string, error) {
	m := urlPattern.FindString(strings.TrimSpace(input))
	if m == "" {
		return "", ErrNoURL
	}
	m = strings.TrimRight(m, ".,);]！】》”’")
	return m, nil
}

// ParseRoom parses a URL (or text containing a URL) into a normalized platform Source.
// Supported: Huya, Douyu, Douyin, Bilibili Live. Xiaohongshu is intentionally excluded.
func ParseRoom(input string) (Source, error) {
	raw, err := ExtractURL(input)
	if err != nil {
		return Source{}, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Port() != "" {
		return Source{}, ErrNoURL
	}

	host := strings.ToLower(u.Hostname())
	segs := cleanPathSegments(u.Path)

	switch {
	case host == "huya.com" || strings.HasSuffix(host, ".huya.com"):
		if len(segs) != 1 || !roomName.MatchString(segs[0]) {
			return Source{}, ErrMissingRoomID
		}
		room := segs[0]
		switch strings.ToLower(room) {
		case "g", "l", "video", "download", "search", "directory", "about", "index", "login", "game":
			return Source{}, ErrMissingRoomID
		}
		return Source{
			Platform:     Huya,
			RoomID:       room,
			CanonicalURL: "https://www.huya.com/" + room,
			RawURL:       raw,
		}, nil

	case host == "douyu.com" || strings.HasSuffix(host, ".douyu.com"):
		room := u.Query().Get("rid")
		if room == "" && (len(segs) == 1 || len(segs) == 2 && segs[0] == "r") {
			room = segs[len(segs)-1]
		}
		if !isDigits(room) {
			return Source{}, ErrMissingRoomID
		}
		return Source{
			Platform:     Douyu,
			RoomID:       room,
			CanonicalURL: "https://www.douyu.com/" + room,
			RawURL:       raw,
		}, nil

	case host == "live.douyin.com" || host == "douyin.com" || strings.HasSuffix(host, ".douyin.com"):
		// Accept live.douyin.com/<room> or web live paths; reject generic video pages.
		if host == "live.douyin.com" && len(segs) == 1 && (isDigits(segs[0]) || douyinAlias.MatchString(segs[0])) {
			room := segs[0]
			return Source{
				Platform:     Douyin,
				RoomID:       room,
				CanonicalURL: "https://live.douyin.com/" + room,
				RawURL:       raw,
			}, nil
		}
		return Source{}, ErrMissingRoomID

	case host == "live.bilibili.com":
		room := ""
		for _, seg := range segs {
			if seg == "blanc" || seg == "h5" || seg == "blackboard" {
				continue
			}
			if isDigits(seg) {
				room = seg
				break
			}
		}
		if room == "" {
			return Source{}, ErrMissingRoomID
		}
		return Source{
			Platform:     Bilibili,
			RoomID:       room,
			CanonicalURL: "https://live.bilibili.com/" + room,
			RawURL:       raw,
		}, nil

	default:
		return Source{}, ErrUnsupportedPlatform
	}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func cleanPathSegments(p string) []string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	out := make([]string, 0, len(parts))
	for _, s := range parts {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}
