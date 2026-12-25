package platform

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const douyuDefaultDID = "10000000000000000000000000001501"

var apiClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var huyaStreamField = regexp.MustCompile(`\bstream"?\s*:\s*`)

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

func safeCookieValue(v string) bool {
	if v == "" {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c < '!' || c > '~' || c == '"' || c == '\\' || c == ',' || c == ';' {
			return false
		}
	}
	return true
}

func filterCookies(cookies []*http.Cookie, allow ...string) []*http.Cookie {
	if len(cookies) == 0 {
		return nil
	}
	allowed := make(map[string]bool, len(allow))
	for _, name := range allow {
		allowed[name] = true
	}
	var out []*http.Cookie
	for _, c := range cookies {
		if c != nil && allowed[c.Name] && safeCookieValue(c.Value) {
			out = append(out, &http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	return out
}

func selectBitrate(rates []int, quality string, lowBandwidth bool) int {
	if lowBandwidth || quality == "low" {
		best := 0
		for _, r := range rates {
			if r > 0 && (best == 0 || r < best) {
				best = r
			}
		}
		return best
	}
	if quality == "medium" {
		has := make(map[int]bool, len(rates))
		for _, r := range rates {
			if r > 0 {
				has[r] = true
			}
		}
		for _, preferred := range []int{2000, 2500, 3000, 4000} {
			if has[preferred] {
				return preferred
			}
		}
		best, bestDist := 0, 0
		for _, r := range rates {
			if r <= 0 {
				continue
			}
			d := r - 2500
			if d < 0 {
				d = -d
			}
			if best == 0 || d < bestDist {
				best, bestDist = r, d
			}
		}
		return best
	}
	return 0
}

// HuyaPlayInfo resolves a Huya live room directly over HTTPS without spawning
// Python or a hidden WebView2 window. Optional cookies are scoped to the
// official room page and never forwarded to FFmpeg or CDN headers.
func HuyaPlayInfo(ctx context.Context, input Input, cookies []*http.Cookie) (Stream, error) {
	if input.Room.Platform != Huya || input.Room.RoomID == "" || input.Room.CanonicalURL == "" {
		return Stream{}, ErrNoStream
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, input.Room.CanonicalURL, nil)
	if err != nil {
		return Stream{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", input.Room.CanonicalURL)
	scoped := filterCookies(cookies, "udb_uid", "yyuid")
	for _, c := range scoped {
		req.AddCookie(c)
	}
	resp, err := apiClient.Do(req)
	if err != nil {
		return Stream{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Stream{}, ErrNoStream
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return Stream{}, err
	}
	uid := uint32(12340000 + rand.IntN(10000))
	stream, err := parseHuyaPage(string(body), input, time.Now().UnixMilli(), uid)
	if err != nil {
		return Stream{}, err
	}
	if len(scoped) > 0 {
		stream.Resolver = "go-huya-account"
	}
	return stream, nil
}

func parseHuyaPage(page string, input Input, nowMs int64, uid uint32) (Stream, error) {
	if roomPresence(Huya, page) == Offline {
		return Stream{}, ErrNoStream
	}
	_, afterConfig, ok := strings.Cut(page, "var hyPlayerConfig")
	if !ok {
		return Stream{}, ErrNoStream
	}
	loc := huyaStreamField.FindStringIndex(afterConfig)
	if loc == nil {
		return Stream{}, ErrNoStream
	}
	rest := strings.TrimLeft(afterConfig[loc[1]:], " \t\r\n")
	if rest == "" {
		return Stream{}, ErrNoStream
	}
	var payloadBytes []byte
	switch rest[0] {
	case '"':
		var encoded string
		if err := json.NewDecoder(strings.NewReader(rest)).Decode(&encoded); err != nil || encoded == "" {
			return Stream{}, ErrNoStream
		}
		decoded, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(encoded)
			if err != nil {
				return Stream{}, ErrNoStream
			}
		}
		payloadBytes = decoded
	case '{':
		var raw json.RawMessage
		if err := json.NewDecoder(strings.NewReader(rest)).Decode(&raw); err != nil {
			return Stream{}, ErrNoStream
		}
		payloadBytes = raw
	default:
		return Stream{}, ErrNoStream
	}

	var data struct {
		Data []struct {
			GameStreamInfoList []struct {
				CDNType    string `json:"sCdnType"`
				StreamName string `json:"sStreamName"`
				FlvURL     string `json:"sFlvUrl"`
				FlvSuffix  string `json:"sFlvUrlSuffix"`
				AntiCode   string `json:"sFlvAntiCode"`
			} `json:"gameStreamInfoList"`
		} `json:"data"`
		VMultiStreamInfo []struct {
			BitRate int `json:"iBitRate"`
		} `json:"vMultiStreamInfo"`
	}
	if err := json.Unmarshal(payloadBytes, &data); err != nil || len(data.Data) == 0 {
		return Stream{}, ErrNoStream
	}
	streams := data.Data[0].GameStreamInfoList
	if len(streams) == 0 {
		return Stream{}, ErrNoStream
	}
	rates := make([]int, 0, len(data.VMultiStreamInfo))
	for _, info := range data.VMultiStreamInfo {
		rates = append(rates, info.BitRate)
	}
	ratio := selectBitrate(rates, input.Quality, input.LowBandwidth)

	sort.SliceStable(streams, func(i, j int) bool {
		return strings.ToUpper(streams[i].CDNType) < strings.ToUpper(streams[j].CDNType)
	})

	convertUID := (uid << 8) | (uid >> 24)
	seqid := int64(uid) + nowMs

	type candidate struct {
		host string
		addr string
	}
	var cands []candidate
	seenURL := make(map[string]bool)
	for _, item := range streams {
		if item.StreamName == "" || item.FlvURL == "" || item.FlvSuffix == "" || item.AntiCode == "" {
			continue
		}
		flvBase := item.FlvURL
		if strings.HasPrefix(strings.ToLower(flvBase), "http://") {
			flvBase = "https://" + flvBase[len("http://"):]
		}
		baseAddr := strings.TrimRight(flvBase, "/") + "/" + item.StreamName + "." + item.FlvSuffix
		u, err := url.Parse(baseAddr)
		if err != nil || !mediaURL(baseAddr) || !strings.HasSuffix(strings.ToLower(u.Hostname()), ".huya.com") {
			continue
		}
		params, err := url.ParseQuery(html.UnescapeString(item.AntiCode))
		if err != nil {
			continue
		}
		fmRaw := params.Get("fm")
		wsTime := params.Get("wsTime")
		if fmRaw == "" || wsTime == "" {
			continue
		}
		fmBytes, err := base64.StdEncoding.DecodeString(fmRaw)
		if err != nil {
			fmBytes, err = base64.RawStdEncoding.DecodeString(fmRaw)
			if err != nil {
				continue
			}
		}
		prefix, _, _ := strings.Cut(string(fmBytes), "_")
		if prefix == "" {
			continue
		}
		ctype := params.Get("ctype")
		if ctype == "" {
			ctype = "huya_live"
		}
		fs := params.Get("fs")
		wsSecretHash := md5Hex(fmt.Sprintf("%d|%s|100", seqid, ctype))
		wsSecret := md5Hex(fmt.Sprintf("%s_%d_%s_%s_%s", prefix, convertUID, item.StreamName, wsSecretHash, wsTime))
		fullAddr := fmt.Sprintf(
			"%s?wsSecret=%s&wsTime=%s&ctype=%s&fs=%s&seqid=%d&u=%d&sdk_sid=%d&ratio=%d&t=100&ver=1&sv=2401090219&codec=264",
			baseAddr,
			wsSecret,
			url.QueryEscape(wsTime),
			url.QueryEscape(ctype),
			url.QueryEscape(fs),
			seqid,
			convertUID,
			nowMs,
			ratio,
		)
		if seenURL[fullAddr] {
			continue
		}
		seenURL[fullAddr] = true
		cands = append(cands, candidate{host: strings.ToLower(u.Hostname()), addr: fullAddr})
	}
	if len(cands) == 0 {
		return Stream{}, ErrNoStream
	}

	// Put distinct CDN hostnames first so a single retry switches CDN edge
	// instead of hitting the same host under an alias like AL / AL13.
	var primary, extra []string
	seenHost := make(map[string]bool)
	for _, c := range cands {
		if !seenHost[c.host] {
			seenHost[c.host] = true
			primary = append(primary, c.addr)
		} else {
			extra = append(extra, c.addr)
		}
	}
	addresses := append(primary, extra...)
	if input.Retry > 0 {
		i := input.Retry % len(addresses)
		addresses = append(addresses[i:], addresses[:i]...)
	}
	variants := make(map[string]http.Header, len(addresses))
	for _, addr := range addresses {
		variants[addr] = http.Header{
			"Origin":     {"https://www.huya.com"},
			"Referer":    {"https://www.huya.com/"},
			"User-Agent": {browserUA},
		}
	}
	return Stream{
		Address:    addresses[0],
		Resolver:   "go-huya",
		alternates: addresses[1:],
		Headers:    variants[addresses[0]],
		variants:   variants,
	}, nil
}

type douyuPlayData struct {
	RtmpURL    string `json:"rtmp_url"`
	RtmpLive   string `json:"rtmp_live"`
	RtmpCDN    string `json:"rtmp_cdn"`
	Multirates []struct {
		Name string `json:"name"`
		Rate int    `json:"rate"`
		Bit  int    `json:"bit"`
	} `json:"multirates"`
	CDNsWithName []struct {
		CDN string `json:"cdn"`
	} `json:"cdnsWithName"`
}

// DouyuPlayInfo resolves a Douyu live room directly over HTTPS with at most
// two API rounds (instead of Streamlink enumerating every bitrate) and prefers
// listed *-h5 CDNs with modern TLS.
func DouyuPlayInfo(ctx context.Context, input Input, cookies []*http.Cookie) (Stream, error) {
	return douyuPlayInfoFrom(ctx, "https://www.douyu.com", input, cookies)
}

func douyuPlayInfoFrom(ctx context.Context, baseURL string, input Input, cookies []*http.Cookie) (Stream, error) {
	if input.Room.Platform != Douyu || input.Room.RoomID == "" {
		return Stream{}, ErrNoStream
	}
	scoped := filterCookies(cookies, "acf_auth", "dy_did")
	did := douyuDefaultDID
	for _, c := range scoped {
		if c.Name == "dy_did" {
			did = c.Value
			break
		}
	}
	ref := input.Room.CanonicalURL
	if ref == "" {
		ref = "https://www.douyu.com/" + input.Room.RoomID
	}

	first, err := douyuRequestPlay(ctx, baseURL, input.Room.RoomID, ref, did, 0, "", scoped)
	if err != nil {
		return Stream{}, err
	}

	rates := make([]int, 0, len(first.Multirates))
	rateByBit := make(map[int]int, len(first.Multirates))
	for _, m := range first.Multirates {
		if m.Bit > 0 {
			rates = append(rates, m.Bit)
			if _, exists := rateByBit[m.Bit]; !exists {
				rateByBit[m.Bit] = m.Rate
			}
		}
	}
	targetRate := 0
	if wantBit := selectBitrate(rates, input.Quality, input.LowBandwidth); wantBit > 0 {
		targetRate = rateByBit[wantBit]
	}

	cdns := douyuCDNOrder(first)
	targetCDN := ""
	if len(cdns) > 0 {
		idx := 0
		if input.Retry > 0 {
			idx = input.Retry % len(cdns)
		}
		targetCDN = cdns[idx]
	}

	chosen := first
	if targetRate != 0 || (targetCDN != "" && targetCDN != first.RtmpCDN) {
		if second, err := douyuRequestPlay(ctx, baseURL, input.Room.RoomID, ref, did, targetRate, targetCDN, scoped); err == nil && second.RtmpURL != "" && second.RtmpLive != "" {
			chosen = second
		}
	}

	address := strings.TrimRight(chosen.RtmpURL, "/") + "/" + strings.TrimLeft(chosen.RtmpLive, "/")
	if !mediaURL(address) {
		return Stream{}, ErrNoStream
	}
	resolver := "go-douyu"
	if len(scoped) > 0 {
		resolver = "go-douyu-account"
	}
	return Stream{
		Address:  address,
		Resolver: resolver,
		Headers: http.Header{
			"User-Agent": {browserUA},
			"Referer":    {"https://www.douyu.com/"},
		},
	}, nil
}

func douyuCDNOrder(d douyuPlayData) []string {
	var h5, other []string
	seen := make(map[string]bool)
	add := func(cdn string) {
		cdn = strings.TrimSpace(cdn)
		if cdn == "" || seen[cdn] {
			return
		}
		seen[cdn] = true
		if strings.HasSuffix(strings.ToLower(cdn), "-h5") {
			h5 = append(h5, cdn)
		} else {
			other = append(other, cdn)
		}
	}
	for _, item := range d.CDNsWithName {
		add(item.CDN)
	}
	add(d.RtmpCDN)
	return append(h5, other...)
}

func douyuRequestPlay(ctx context.Context, baseURL, roomID, ref, did string, rate int, cdn string, cookies []*http.Cookie) (douyuPlayData, error) {
	encURL := fmt.Sprintf("%s/wgapi/livenc/liveweb/websec/getEncryption?did=%s", strings.TrimRight(baseURL, "/"), url.QueryEscape(did))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, encURL, nil)
	if err != nil {
		return douyuPlayData{}, err
	}
	req.Header.Set("User-Agent", browserUA)
	req.Header.Set("Referer", ref)
	resp, err := apiClient.Do(req)
	if err != nil {
		return douyuPlayData{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return douyuPlayData{}, ErrNoStream
	}
	ts := time.Now().Unix()
	if dateHeader := resp.Header.Get("Date"); dateHeader != "" {
		if parsed, err := http.ParseTime(dateHeader); err == nil {
			ts = parsed.Unix()
		}
	}
	var encResp struct {
		Error int             `json:"error"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&encResp); err != nil || encResp.Error != 0 {
		return douyuPlayData{}, ErrNoStream
	}
	var params struct {
		Key       string `json:"key"`
		RandStr   string `json:"rand_str"`
		EncTime   int    `json:"enc_time"`
		EncData   string `json:"enc_data"`
		IsSpecial int    `json:"is_special"`
	}
	if err := json.Unmarshal(encResp.Data, &params); err != nil || params.EncTime < 0 || params.EncTime > 1000 || params.Key == "" || params.EncData == "" {
		return douyuPlayData{}, ErrNoStream
	}
	val := params.RandStr
	for i := 0; i < params.EncTime; i++ {
		val = md5Hex(val + params.Key)
	}
	suffix := ""
	if params.IsSpecial != 1 {
		suffix = roomID + strconv.FormatInt(ts, 10)
	}
	auth := md5Hex(val + params.Key + suffix)

	form := url.Values{
		"enc_data": {params.EncData},
		"tt":       {strconv.FormatInt(ts, 10)},
		"did":      {did},
		"auth":     {auth},
		"cdn":      {cdn},
		"rate":     {strconv.Itoa(rate)},
		"hevc":     {"0"},
		"fa":       {"0"},
		"ive":      {"0"},
	}
	playURL := fmt.Sprintf("%s/lapi/live/getH5PlayV1/%s", strings.TrimRight(baseURL, "/"), url.PathEscape(roomID))
	playReq, err := http.NewRequestWithContext(ctx, http.MethodPost, playURL, bytes.NewBufferString(form.Encode()))
	if err != nil {
		return douyuPlayData{}, err
	}
	playReq.Header.Set("User-Agent", browserUA)
	playReq.Header.Set("Referer", ref)
	playReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		playReq.AddCookie(c)
	}
	playResp, err := apiClient.Do(playReq)
	if err != nil {
		return douyuPlayData{}, err
	}
	defer playResp.Body.Close()
	if playResp.StatusCode != http.StatusOK {
		return douyuPlayData{}, ErrNoStream
	}
	var playEnvelope struct {
		Error int             `json:"error"`
		Data  json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(playResp.Body, 2<<20)).Decode(&playEnvelope); err != nil || playEnvelope.Error != 0 {
		return douyuPlayData{}, ErrNoStream
	}
	var play douyuPlayData
	if err := json.Unmarshal(playEnvelope.Data, &play); err != nil || play.RtmpURL == "" || play.RtmpLive == "" {
		return douyuPlayData{}, ErrNoStream
	}
	return play, nil
}
