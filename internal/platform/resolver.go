package platform

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Input struct {
	Room         Source
	Address      string
	File         bool
	LowBandwidth bool
	// On an early disconnect give another resolver one chance.
	FailedResolver string
	Quality        string
	Retry          int
}

type Stream struct {
	Address      string
	File         bool
	Headers      http.Header
	Resolver     string
	LowBandwidth bool
	alternates   []string
	variants     map[string]http.Header
}

type StreamResolver interface {
	Resolve(context.Context, Input) (Stream, error)
}

type ResolverFunc func(context.Context, Input) (Stream, error)

func (f ResolverFunc) Resolve(ctx context.Context, input Input) (Stream, error) {
	return f(ctx, input)
}

var ErrNoStream = errors.New("没有可播放的音视频流")

var errAbovePreferredHeight = errors.New("stream exceeds preferred height")

// ParseInput keeps the frozen room parser as the platform allowlist.
func ParseInput(s string) (Input, error) {
	s = strings.TrimSpace(s)
	if fi, err := os.Stat(s); err == nil && fi.Mode().IsRegular() {
		path, err := filepath.Abs(s)
		return Input{Address: path, File: true}, err
	}
	raw, err := ExtractURL(s)
	if err != nil {
		return Input{}, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil {
		return Input{}, ErrNoURL
	}
	host := strings.ToLower(u.Hostname())
	if host == "xiaohongshu.com" || strings.HasSuffix(host, ".xiaohongshu.com") || host == "xhslink.com" || strings.HasSuffix(host, ".xhslink.com") {
		return Input{}, ErrUnsupportedPlatform
	}
	if mediaURL(raw) {
		return Input{Address: raw}, nil
	}
	room, err := ParseRoom(raw)
	if err != nil {
		return Input{}, err
	}
	return Input{Room: room}, nil
}

// ParseInputs accepts one link per line, or several links in pasted text.
func ParseInputs(text string) []Input {
	var inputs []Input
	for _, line := range strings.Split(text, "\n") {
		if input, err := ParseInput(line); err == nil && input.File {
			inputs = append(inputs, input)
			continue
		}
		for _, item := range urlPattern.FindAllString(line, -1) {
			if input, err := ParseInput(item); err == nil {
				inputs = append(inputs, input)
			}
		}
	}
	return inputs
}

type Chain struct {
	Layers  []StreamResolver
	Probe   func(context.Context, Stream) error
	Timeout time.Duration
	// ForCapture leaves single-use FLV connections to the actual FFmpeg
	// reader. Diagnostic room checks still probe every candidate.
	ForCapture bool
}

func (c Chain) needsProbe(in Input, stream Stream) bool {
	if c.Probe == nil || c.ForCapture && len(stream.variants) > 0 {
		return false
	}
	if !c.ForCapture || in.Room.Platform != Douyu || (stream.Resolver != "streamlink" && stream.Resolver != "go-douyu" && stream.Resolver != "go-douyu-account") {
		return true
	}
	u, err := url.Parse(stream.Address)
	return err != nil || !strings.EqualFold(filepath.Ext(u.Path), ".flv")
}

func (c Chain) Resolve(ctx context.Context, in Input) (Stream, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
	}
	layers := c.Layers
	if in.Address != "" {
		layers = []StreamResolver{ResolverFunc(func(context.Context, Input) (Stream, error) {
			return Stream{Address: in.Address, File: in.File, Resolver: "direct"}, nil
		})}
	}
	var fallback Stream
	for _, layer := range layers {
		if err := ctx.Err(); err != nil {
			return Stream{}, err
		}
		attempt, cancel := context.WithTimeout(ctx, timeout)
		stream, err := layer.Resolve(attempt, in)
		if err == nil && stream.Address != "" && (in.FailedResolver == "" || stream.Resolver != in.FailedResolver) {
			stream.LowBandwidth = in.LowBandwidth
			addresses := append([]string{stream.Address}, stream.alternates...)
			stream.alternates = nil
			for _, address := range addresses {
				if attempt.Err() != nil {
					break
				}
				stream.Address = address
				if h := stream.variants[address]; h != nil {
					stream.Headers = h
				}
				if c.needsProbe(in, stream) {
					probe := attempt
					stop := func() {}
					if len(addresses) > 1 {
						probe, stop = context.WithTimeout(attempt, 3*time.Second)
					}
					err = c.Probe(probe, stream)
					stop()
				}
				if errors.Is(err, errAbovePreferredHeight) && fallback.Address == "" {
					fallback = stream
				}
				if err == nil {
					cancel()
					return stream, nil
				}
			}
		}
		cancel()
	}
	if err := ctx.Err(); err != nil {
		return Stream{}, err
	}
	if fallback.Address != "" {
		return fallback, nil
	}
	if in.LowBandwidth {
		in.LowBandwidth = false
		return c.Resolve(ctx, in)
	}
	return Stream{}, ErrNoStream
}

const browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

var mediaPattern = regexp.MustCompile(`(?i)https?://[^\s"'<>,]+?\.(?:m3u8|flv)(?:\?[^\s"'<>,]*)?`)

func mediaURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	switch strings.ToLower(filepath.Ext(u.Path)) {
	case ".m3u8", ".flv", ".ts", ".mp4", ".mkv", ".mov":
		return true
	}
	return false
}

func PublicPage(ctx context.Context, input Input) (Stream, error) {
	switch input.Room.Platform {
	case Bilibili:
		if s, err := resolveBilibiliPlayInfo(ctx, input); err == nil {
			return s, nil
		}
	case Huya:
		if s, err := HuyaPlayInfo(ctx, input, nil); err == nil {
			return s, nil
		}
	case Douyu:
		if s, err := DouyuPlayInfo(ctx, input, nil); err == nil {
			return s, nil
		}
	}
	return PublicHTML(ctx, input)
}

// PublicHTML scrapes playable media URLs directly from the room web page
// without re-querying platform playinfo APIs that an earlier layer already tried.
func PublicHTML(ctx context.Context, input Input) (Stream, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, input.Room.CanonicalURL, nil)
	if err != nil {
		return Stream{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return Stream{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Stream{}, ErrNoStream
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Stream{}, err
	}
	page := strings.NewReplacer(`\u002F`, "/", `\u002f`, "/", `\u0026`, "&", `\/`, "/", "&amp;", "&").Replace(string(b))
	for _, candidate := range mediaPattern.FindAllString(page, -1) {
		if mediaURL(candidate) {
			return Stream{Address: candidate, Resolver: "go", Headers: http.Header{"User-Agent": {browserUA}, "Referer": {input.Room.CanonicalURL}}}, nil
		}
	}
	return Stream{}, ErrNoStream
}

func resolveBilibiliPlayInfo(ctx context.Context, input Input) (Stream, error) {
	return BilibiliPlayInfo(ctx, input, nil)
}

// BilibiliPlayInfo uses the session only on the platform API. The returned
// stream never carries account data into the subprocess or CDN headers.
func BilibiliPlayInfo(ctx context.Context, input Input, session *http.Cookie) (Stream, error) {
	qn := "10000"
	if input.Quality == "medium" {
		qn = "250"
	}
	if input.LowBandwidth || input.Quality == "low" {
		qn = "150"
	}
	apiURL := fmt.Sprintf("https://api.live.bilibili.com/xlive/web-room/v2/index/getRoomPlayInfo?room_id=%s&protocol=0,1&format=0,1,2&codec=0,1&qn=%s&platform=web", url.QueryEscape(input.Room.RoomID), qn)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return Stream{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", input.Room.CanonicalURL)
	if session != nil {
		req.AddCookie(session)
	}
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return Stream{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Stream{}, ErrNoStream
	}
	return parseBilibiliPlayInfo(io.LimitReader(resp.Body, 2<<20))
}

func parseBilibiliPlayInfo(body io.Reader) (Stream, error) {
	var payload struct {
		Code int `json:"code"`
		Data struct {
			LiveStatus  int `json:"live_status"`
			PlayurlInfo struct {
				Playurl struct {
					Stream []struct {
						ProtocolName string `json:"protocol_name"`
						Format       []struct {
							FormatName string `json:"format_name"`
							Codec      []struct {
								CodecName string `json:"codec_name"`
								BaseURL   string `json:"base_url"`
								URLInfo   []struct {
									Host  string `json:"host"`
									Extra string `json:"extra"`
								} `json:"url_info"`
							} `json:"codec"`
						} `json:"format"`
					} `json:"stream"`
				} `json:"playurl"`
			} `json:"playurl_info"`
		} `json:"data"`
	}
	if err := json.NewDecoder(body).Decode(&payload); err != nil || payload.Code != 0 || payload.Data.LiveStatus != 1 {
		return Stream{}, ErrNoStream
	}
	// Prefer AVC and progressive FLV. Source HLS (including fMP4) is
	// demuxed by FFmpeg and remuxed into the local MPEG-TS ring.
	type cand struct {
		addr  string
		score int
	}
	var candidates []cand
	for _, st := range payload.Data.PlayurlInfo.Playurl.Stream {
		for _, f := range st.Format {
			var score int
			switch {
			case st.ProtocolName == "http_stream" && f.FormatName == "flv":
				score = 3
			case st.ProtocolName == "http_hls" && f.FormatName == "ts":
				score = 2
			case st.ProtocolName == "http_hls" && f.FormatName == "fmp4":
				score = 1
			default:
				continue
			}
			for _, c := range f.Codec {
				if c.CodecName != "avc" && c.CodecName != "hevc" {
					continue
				}
				for idx, u := range c.URLInfo {
					addr := u.Host + c.BaseURL + u.Extra
					if !mediaURL(addr) {
						continue
					}
					sc := score * 2
					if c.CodecName == "avc" {
						sc += 8
					}
					if idx == 0 {
						sc += 1
					}
					candidates = append(candidates, cand{addr: addr, score: sc})
				}
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].score > candidates[j].score })
	var addresses []string
	seen := make(map[string]bool)
	for _, c := range candidates {
		if !seen[c.addr] {
			seen[c.addr] = true
			addresses = append(addresses, c.addr)
			if len(addresses) == 6 {
				break
			}
		}
	}
	if len(addresses) == 0 {
		return Stream{}, ErrNoStream
	}
	return Stream{
		Address:    addresses[0],
		Resolver:   "go-bilibili",
		alternates: addresses[1:],
		Headers: http.Header{
			"User-Agent": {browserUA},
			"Referer":    {"https://live.bilibili.com/"},
		},
	}, nil
}

func CLI(path, name string) StreamResolver {
	return ResolverFunc(func(ctx context.Context, input Input) (Stream, error) {
		if path == "" || !strings.EqualFold(filepath.Ext(path), ".exe") {
			return Stream{}, ErrNoStream
		}
		var args []string
		switch name {
		case "yt-dlp":
			quality := "b"
			if input.LowBandwidth || input.Quality == "medium" {
				quality = "b[height<=720]/worst"
			}
			if input.Quality == "low" {
				quality = "b[height<=540]/worst"
			}
			args = []string{"--ignore-config", "--no-playlist", "-f", quality, "-J", "--", input.Room.CanonicalURL}
		case "streamlink":
			quality := "best"
			if input.LowBandwidth || input.Quality == "medium" {
				quality = "720p,540p,480p,360p,worst"
			}
			if input.Quality == "low" {
				quality = "540p,480p,360p,worst"
			}
			args = []string{"--stream-url", input.Room.CanonicalURL, quality}
			if input.Room.Platform == Huya || input.Room.Platform == Douyin {
				args = []string{"--json", input.Room.CanonicalURL}
			}
		default:
			return Stream{}, ErrNoStream
		}
		cmd := exec.CommandContext(ctx, path, args...)
		HideWindow(cmd)
		cmd.WaitDelay = time.Second
		output, err := cmd.Output()
		if err != nil {
			return Stream{}, ErrNoStream
		}
		if name == "streamlink" && (input.Room.Platform == Huya || input.Room.Platform == Douyin) {
			return huyaStreams(output, input)
		}
		address := strings.TrimSpace(string(output))
		headers := make(http.Header)
		if name == "yt-dlp" {
			var result struct {
				URL     string
				Headers map[string]string `json:"http_headers"`
			}
			if err := json.Unmarshal(output, &result); err != nil {
				return Stream{}, ErrNoStream
			}
			address = result.URL
			for k, v := range result.Headers {
				headers.Set(k, v)
			}
		}
		u, err := url.Parse(address)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return Stream{}, ErrNoStream
		}
		if headers.Get("Referer") == "" {
			headers.Set("Referer", input.Room.CanonicalURL)
		}
		return Stream{Address: address, Headers: headers, Resolver: name}, nil
	})
}

// FFmpegInput limits nested protocols and keeps authorization headers on the
// process arguments instead of emitting them to diagnostic logs.
func (s Stream) FFmpegInput() []string {
	if s.File {
		return []string{"-i", s.Address}
	}
	var b strings.Builder
	for k, vs := range s.Headers {
		if strings.ContainsAny(k, "\r\n:") {
			continue
		}
		for _, v := range vs {
			if !strings.ContainsAny(v, "\r\n") {
				fmt.Fprintf(&b, "%s: %s\r\n", k, v)
			}
		}
	}
	args := []string{"-protocol_whitelist", "http,https,tcp,tls,crypto", "-rw_timeout", "5000000"}
	if b.Len() != 0 {
		args = append(args, "-headers", b.String())
	}
	return append(args, "-i", s.Address)
}

func Probe(ffprobe string) func(context.Context, Stream) error {
	return func(ctx context.Context, stream Stream) error {
		args := []string{"-v", "error", "-analyzeduration", "1500000", "-probesize", "768000"}
		args = append(args, stream.FFmpegInput()...)
		args = append(args, "-show_entries", "stream=codec_type,codec_name,height:stream_disposition=attached_pic", "-of", "json")
		cmd := exec.CommandContext(ctx, ffprobe, args...)
		HideWindow(cmd)
		b, err := cmd.Output()
		if err != nil {
			return ErrNoStream
		}
		var data struct {
			Streams []struct {
				Type        string `json:"codec_type"`
				Codec       string `json:"codec_name"`
				Height      int    `json:"height"`
				Disposition struct {
					Picture int `json:"attached_pic"`
				}
			}
		}
		if json.Unmarshal(b, &data) != nil {
			return ErrNoStream
		}
		video, audio, low := false, false, false
		for _, s := range data.Streams {
			if s.Type == "video" && s.Disposition.Picture == 0 && (s.Codec == "h264" || s.Codec == "hevc") {
				video = true
				low = low || s.Height <= 720
			}
			if s.Type == "audio" {
				audio = true
			}
		}
		if !video || !audio {
			return ErrNoStream
		}
		if stream.LowBandwidth && !low {
			return errAbovePreferredHeight
		}
		return nil
	}
}

// Huya exposes several independent CDNs for each rendition. Keep the
// resolver's preferred rendition first and let Chain probe alternate URLs.
func huyaStreams(data []byte, in Input) (Stream, error) {
	var out struct {
		Streams map[string]struct {
			URL     string
			Headers map[string]string
		}
	}
	if json.Unmarshal(data, &out) != nil {
		return Stream{}, ErrNoStream
	}
	quality := "best"
	if in.LowBandwidth || in.Quality == "low" {
		quality = "worst"
	}
	if in.Room.Platform == Douyin {
		order := []string{"full_hd1", "hd1", "sd2", "sd1"}
		if in.Quality == "medium" {
			order = order[1:]
		}
		if quality == "worst" {
			order = []string{"sd2", "sd1", "worst", "hd1"}
		}
		for _, key := range order {
			if out.Streams[key].URL != "" {
				quality = key
				break
			}
		}
	}
	preferred := out.Streams[quality].URL
	var names []string
	tier := ""
	for name, item := range out.Streams {
		if in.Room.Platform == Douyin {
			if name != "best" && name != "worst" {
				names = append(names, name)
			}
			continue
		}
		if _, suffix, ok := strings.Cut(name, "_"); ok {
			if item.URL == preferred {
				tier = suffix
			}
			names = append(names, name)
		}
	}
	if in.Room.Platform != Douyin && in.Quality == "medium" && !in.LowBandwidth {
		for _, suffix := range []string{"2000k", "2500k", "3000k", "4000k"} {
			for _, name := range names {
				if strings.HasSuffix(name, "_"+suffix) {
					tier = suffix
					preferred = ""
					break
				}
			}
			if preferred == "" {
				break
			}
		}
	}
	rank := func(name string) int {
		_, suffix, _ := strings.Cut(name, "_")
		if suffix == tier {
			return 0
		}
		if suffix == "4000k" {
			return 1
		}
		return 2
	}
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		return a < b
	})
	seen := map[string]bool{}
	var addresses []string
	variants := map[string]http.Header{}
	if preferred != "" {
		names = append([]string{quality}, names...)
	}
	for _, name := range names {
		raw := out.Streams[name].URL
		u, err := url.Parse(raw)
		if err != nil || seen[raw] || !mediaURL(raw) || in.Room.Platform != Douyin && !strings.HasSuffix(strings.ToLower(u.Hostname()), ".huya.com") {
			continue
		}
		seen[raw] = true
		h := http.Header{"Referer": {in.Room.CanonicalURL}, "User-Agent": {browserUA}}
		for k, v := range out.Streams[name].Headers {
			switch http.CanonicalHeaderKey(k) {
			case "Origin", "Referer", "User-Agent":
				h.Set(k, v)
			}
		}
		variants[raw] = h
		addresses = append(addresses, raw)
	}
	if len(addresses) == 0 {
		return Stream{}, ErrNoStream
	}
	i := in.Retry % len(addresses)
	addresses = append(addresses[i:], addresses[:i]...)
	return Stream{Resolver: "streamlink", Address: addresses[0], alternates: addresses[1:], Headers: variants[addresses[0]], variants: variants}, nil
}
