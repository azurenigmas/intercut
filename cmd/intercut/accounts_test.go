//go:build !(js && wasm)

package main

import (
	"testing"
	"time"

	"github.com/azurenigmas/intercut/internal/platform"
	"github.com/egoist/mygo"
)

func TestPlatformProfiles(t *testing.T) {
	if accountSites[platform.Huya].saved([]mygo.Cookie{{Name: "udb_passdata", Value: "guest"}}, time.Now()) {
		t.Fatal("Huya visitor marked as signed in")
	}
	seen := map[*mygo.Session]bool{}
	for _, k := range []platform.Kind{platform.Huya, platform.Douyu, platform.Douyin, platform.Bilibili} {
		site := accountSites[k]
		session := accountSession(k)
		if session != accountSession(k) || session.IsEphemeral() || seen[session] {
			t.Fatal(k)
		}
		seen[session] = true
		if !site.allows(site.home) || !site.allows("https://passport."+site.domain+"/login") {
			t.Fatal(k)
		}
		for _, bad := range []string{"http://" + site.domain, "https://" + site.domain + ".example.org", "https://bad" + site.domain, "https://evil.test@" + site.domain, "https://" + site.domain + ":8080"} {
			if site.allows(bad) {
				t.Fatal(bad)
			}
		}
		now := time.Now()
		c := mygo.Cookie{Name: site.markers[0], Value: "test", Expires: now.Add(time.Hour)}
		if !site.saved([]mygo.Cookie{c}, now) || site.saved([]mygo.Cookie{c}, now.Add(time.Hour)) || site.saved([]mygo.Cookie{{Name: "visitor", Value: "1"}}, now) {
			t.Fatal(k)
		}
	}
}

func TestScanBounds(t *testing.T) {
	if state, ok := scanBounds([]any{175.48, 217.72, 160.08, 160.12}); !ok || state.Size < 160 {
		t.Fatal(state)
	}
	for _, bad := range []any{nil, []any{}, []any{0., 0., 0., 0.}, []any{100., 100., 180., 30.}, []any{900., 200., 160., 160.}, []any{5., -5., 150., 150.}, []any{"invalid", 200., 160., 160.}} {
		if _, ok := scanBounds(bad); ok {
			t.Fatalf("invalid QR viewport: %v", bad)
		}
	}
}
