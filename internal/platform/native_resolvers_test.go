package platform

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestHuyaParseBase64AndJSON(t *testing.T) {
	fm := base64.StdEncoding.EncodeToString([]byte("secretprefix_$0_$1_$2_$3"))
	anti := "wsSecret=old&amp;wsTime=6789abcd&amp;fm=" + url.QueryEscape(fm) + "&amp;ctype=huya_live&amp;fs=bgct"
	payload := `{"data":[{"gameStreamInfoList":[` +
		`{"sCdnType":"TX","sStreamName":"room1","sFlvUrl":"http://tx.flv.huya.com/src","sFlvUrlSuffix":"flv","sFlvAntiCode":"` + anti + `"},` +
		`{"sCdnType":"AL","sStreamName":"room1","sFlvUrl":"http://al.flv.huya.com/src","sFlvUrlSuffix":"flv","sFlvAntiCode":"` + anti + `"},` +
		`{"sCdnType":"AL13","sStreamName":"room1_alt","sFlvUrl":"https://al.flv.huya.com/src","sFlvUrlSuffix":"flv","sFlvAntiCode":"` + anti + `"},` +
		`{"sCdnType":"BAD","sStreamName":"room1","sFlvUrl":"https://evil.example/src","sFlvUrlSuffix":"flv","sFlvAntiCode":"` + anti + `"},` +
		`{"sCdnType":"HS","sStreamName":"room1","sFlvUrl":"https://hs.flv.huya.com/src","sFlvUrlSuffix":"flv","sFlvAntiCode":"` + anti + `"}` +
		`]}],"vMultiStreamInfo":[{"iBitRate":0},{"iBitRate":4000},{"iBitRate":2000},{"iBitRate":500}]}`

	pageB64 := `var TT_ROOM_DATA = {"isOn":true}; var hyPlayerConfig = {"stream":"` + base64.StdEncoding.EncodeToString([]byte(payload)) + `"};`
	in, _ := ParseInput("https://www.huya.com/660002")

	s, err := parseHuyaPage(pageB64, in, 1700000000000, 12345678)
	if err != nil {
		t.Fatalf("parseHuyaPage failed: %v", err)
	}
	if s.Resolver != "go-huya" {
		t.Fatalf("resolver = %q, want go-huya", s.Resolver)
	}
	// Distinct hostnames come first (AL -> al.flv.huya.com, HS -> hs.flv.huya.com, TX -> tx.flv.huya.com), then AL13.
	all := append([]string{s.Address}, s.alternates...)
	if len(all) != 4 {
		t.Fatalf("got %d streams, want 4: %v", len(all), all)
	}
	wantHosts := []string{"al.flv.huya.com", "hs.flv.huya.com", "tx.flv.huya.com", "al.flv.huya.com"}
	for i, raw := range all {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" || u.Hostname() != wantHosts[i] {
			t.Fatalf("stream[%d] = %q, want https://%s", i, raw, wantHosts[i])
		}
		if u.Query().Get("ratio") != "0" {
			t.Fatalf("stream[%d] ratio = %q, want 0", i, u.Query().Get("ratio"))
		}
	}
	if s.Headers.Get("Origin") != "https://www.huya.com" || s.Headers.Get("Referer") != "https://www.huya.com/" || s.Headers.Get("Cookie") != "" {
		t.Fatalf("unexpected headers: %+v", s.Headers)
	}

	// Retry=1 rotates immediately to a different CDN host (hs.flv.huya.com).
	in.Retry = 1
	s1, err := parseHuyaPage(pageB64, in, 1700000000000, 12345678)
	if err != nil || !strings.Contains(s1.Address, "hs.flv.huya.com") {
		t.Fatalf("retry=1 got %q (%v), want hs.flv.huya.com", s1.Address, err)
	}

	// Quality selection: medium -> 2000, low -> 500.
	in.Retry = 0
	in.Quality = "medium"
	sm, err := parseHuyaPage(pageB64, in, 1700000000000, 12345678)
	if err != nil || !strings.Contains(sm.Address, "ratio=2000") {
		t.Fatalf("medium quality got %q (%v)", sm.Address, err)
	}
	in.Quality = "low"
	sl, err := parseHuyaPage(pageB64, in, 1700000000000, 12345678)
	if err != nil || !strings.Contains(sl.Address, "ratio=500") {
		t.Fatalf("low quality got %q (%v)", sl.Address, err)
	}

	// Inline JSON object stream format also works.
	pageJSON := `var TT_ROOM_DATA = {"isOn":true}; var hyPlayerConfig = {stream: ` + payload + `};`
	in.Quality = ""
	if _, err := parseHuyaPage(pageJSON, in, 1700000000000, 12345678); err != nil {
		t.Fatalf("inline JSON stream failed: %v", err)
	}

	// Offline room fails fast.
	offline := `var TT_ROOM_DATA = {"isOn":false}; var hyPlayerConfig = {stream: ` + payload + `};`
	if _, err := parseHuyaPage(offline, in, 1700000000000, 12345678); err == nil {
		t.Fatal("expected offline Huya room to fail")
	}

	// ForCapture skips Probe because variants are populated.
	c := Chain{
		ForCapture: true,
		Layers: []StreamResolver{ResolverFunc(func(_ context.Context, i Input) (Stream, error) {
			return parseHuyaPage(pageB64, i, 1700000000000, 12345678)
		})},
		Probe: func(_ context.Context, _ Stream) error {
			t.Fatal("go-huya capture should not probe")
			return nil
		},
	}
	if _, err := c.Resolve(t.Context(), in); err != nil {
		t.Fatalf("chain resolve failed: %v", err)
	}
}

func TestDouyuPlayInfoPrefersH5CDNAndQuality(t *testing.T) {
	var playCalls []url.Values
	var gotCookies []string
	encSpecial := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/wgapi/livenc/liveweb/websec/getEncryption"):
			w.Header().Set("Date", "Thu, 24 Dec 2026 15:00:00 GMT")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": 0,
				"data": map[string]any{
					"key":        "secretkey",
					"rand_str":   "seed",
					"enc_time":   2,
					"enc_data":   "opaque",
					"is_special": encSpecial,
				},
			})
		case strings.HasPrefix(r.URL.Path, "/lapi/live/getH5PlayV1/"):
			if err := r.ParseForm(); err != nil {
				t.Fatalf("ParseForm: %v", err)
			}
			playCalls = append(playCalls, r.PostForm)
			gotCookies = append(gotCookies, r.Header.Get("Cookie"))
			rid := strings.TrimPrefix(r.URL.Path, "/lapi/live/getH5PlayV1/")
			if rid == "999" {
				_ = json.NewEncoder(w).Encode(map[string]any{"error": -5, "data": ""})
				return
			}
			// Verify MD5 auth matches protocol.
			v := md5Hex(md5Hex("seed"+"secretkey") + "secretkey")
			suffix := rid + r.PostForm.Get("tt")
			if encSpecial == 1 {
				suffix = ""
			}
			wantAuth := md5Hex(v + "secretkey" + suffix)
			if r.PostForm.Get("auth") != wantAuth {
				t.Fatalf("auth = %q, want %q", r.PostForm.Get("auth"), wantAuth)
			}
			cdn := r.PostForm.Get("cdn")
			if cdn == "" {
				cdn = "scdnctshh"
			}
			host := "https://stream.edgesrv.com:443/live"
			if cdn == "hw-h5" {
				host = "https://hw1a.douyucdn2.cn/live"
			}
			rate := r.PostForm.Get("rate")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error": 0,
				"data": map[string]any{
					"rtmp_url":  host,
					"rtmp_live": rid + "_r" + rate + ".flv?token=abc",
					"rtmp_cdn":  cdn,
					"multirates": []map[string]any{
						{"name": "原画", "rate": 0, "bit": 10000},
						{"name": "蓝光4M", "rate": 4, "bit": 4000},
						{"name": "超清", "rate": 3, "bit": 2000},
						{"name": "高清", "rate": 2, "bit": 900},
					},
					"cdnsWithName": []map[string]any{
						{"cdn": "scdnctshh"},
						{"cdn": "hw-h5"},
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	in, _ := ParseInput("https://www.douyu.com/36252")
	s, err := douyuPlayInfoFrom(t.Context(), server.URL, in, nil)
	if err != nil {
		t.Fatalf("douyuPlayInfoFrom failed: %v", err)
	}
	if s.Resolver != "go-douyu" || s.Address != "https://hw1a.douyucdn2.cn/live/36252_r0.flv?token=abc" {
		t.Fatalf("unexpected stream: %+v", s)
	}
	if len(playCalls) != 2 || playCalls[0].Get("cdn") != "" || playCalls[1].Get("cdn") != "hw-h5" || playCalls[1].Get("rate") != "0" {
		t.Fatalf("unexpected play calls: %+v", playCalls)
	}

	// Medium quality picks bit=2000 -> rate=3 and still uses hw-h5 in 2 calls.
	playCalls = nil
	in.Quality = "medium"
	sm, err := douyuPlayInfoFrom(t.Context(), server.URL, in, nil)
	if err != nil || !strings.Contains(sm.Address, "36252_r3.flv") || !strings.Contains(sm.Address, "hw1a.douyucdn2.cn") {
		t.Fatalf("medium stream = %+v, err = %v", sm, err)
	}

	// Low quality picks bit=900 -> rate=2; Retry=1 rotates to scdnctshh; is_special=1 skips rid+tt suffix.
	playCalls = nil
	encSpecial = 1
	in.Quality = "low"
	in.Retry = 1
	sl, err := douyuPlayInfoFrom(t.Context(), server.URL, in, nil)
	if err != nil || !strings.Contains(sl.Address, "36252_r2.flv") || !strings.Contains(sl.Address, "edgesrv.com") {
		t.Fatalf("low retry stream = %+v, err = %v", sl, err)
	}

	// Account cookies are scoped to API request only and never placed on Stream.Headers.
	playCalls = nil
	gotCookies = nil
	in.Quality = ""
	in.Retry = 0
	cookies := []*http.Cookie{
		{Name: "acf_auth", Value: "tok123"},
		{Name: "dy_did", Value: "customdid123"},
		{Name: "ignored_cookie", Value: "nope"},
	}
	sa, err := douyuPlayInfoFrom(t.Context(), server.URL, in, cookies)
	if err != nil || sa.Resolver != "go-douyu-account" {
		t.Fatalf("account stream = %+v, err = %v", sa, err)
	}
	if sa.Headers.Get("Cookie") != "" {
		t.Fatalf("account cookie leaked into stream headers: %+v", sa.Headers)
	}
	if len(gotCookies) == 0 || !strings.Contains(gotCookies[0], "acf_auth=tok123") || strings.Contains(gotCookies[0], "ignored_cookie") {
		t.Fatalf("unexpected API cookies: %v", gotCookies)
	}
	if playCalls[0].Get("did") != "customdid123" {
		t.Fatalf("did = %q, want customdid123", playCalls[0].Get("did"))
	}

	// Offline room fails fast.
	off, _ := ParseInput("https://www.douyu.com/999")
	if _, err := douyuPlayInfoFrom(t.Context(), server.URL, off, nil); err == nil {
		t.Fatal("expected offline Douyu room to fail")
	}

	// Chain.needsProbe skips ffprobe for go-douyu and go-douyu-account FLV during capture.
	var probes int
	for _, res := range []string{"go-douyu", "go-douyu-account"} {
		c := Chain{
			ForCapture: true,
			Layers: []StreamResolver{ResolverFunc(func(_ context.Context, _ Input) (Stream, error) {
				return Stream{Address: "https://hw1a.douyucdn2.cn/live/36252.flv?x=1", Resolver: res}, nil
			})},
			Probe: func(_ context.Context, _ Stream) error {
				probes++
				return nil
			},
		}
		if _, err := c.Resolve(t.Context(), in); err != nil {
			t.Fatalf("capture resolve %s: %v", res, err)
		}
	}
	if probes != 0 {
		t.Fatalf("probes = %d, want 0 for go-douyu capture FLV", probes)
	}
}
