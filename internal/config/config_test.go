package config

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/azurenigmas/intercut/internal/platform"
)

func TestSaveAndLoad(t *testing.T) {
	p := filepath.Join(t.TempDir(), "workspace.json")

	// Missing file returns defaults.
	got, err := Load(p)
	if err != nil {
		t.Fatalf("load missing: %v", err)
	}
	if got.Settings.BufferSeconds != 60 || got.Settings.TargetLUFS != -14.0 {
		t.Fatalf("unexpected defaults: %+v", got.Settings)
	}

	got.Casters = append(got.Casters, Caster{
		ID:         "caster-a",
		Name:       "Caster A",
		Platform:   platform.Huya,
		RoomID:     "660000",
		URL:        "https://www.huya.com/660000",
		Preference: More,
		Enabled:    true,
	})
	if err := Save(p, got); err != nil {
		t.Fatalf("save: %v", err)
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if len(loaded.Casters) != 1 || loaded.Casters[0].Preference != More {
		t.Fatalf("unexpected reloaded casters: %+v", loaded.Casters)
	}
}

func TestLegacyPreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.json")
	data := []byte(`{"library":[{"url":"https://www.huya.com/1","preference_weight":2,"cleanliness":"low"},{"id":"b","preference_weight":0.5}],"groups":[{"id":"g","members":["huya:1","b"]},{"id":"h","members":["huya:1"]}],"casters":[{"preference_weight":2},{"preference_weight":0.75},{"preference_weight":1.5},{"preference_weight":0.25}]}`)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		ws, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		for i, want := range []Preference{More, Normal, Normal, Less} {
			if ws.Casters[i].Preference != want {
				t.Fatal(ws.Casters)
			}
		}
		if ws.Library[0].Preference != Normal || ws.Groups[0].Preferences["huya:1"] != More || ws.Groups[0].Preferences["b"] != Less || ws.Groups[1].Preferences["huya:1"] != More {
			t.Fatal(ws)
		}
		if err := Save(path, ws); err != nil {
			t.Fatal(err)
		}
		data, err = os.ReadFile(path)
		if err != nil || bytes.Contains(data, []byte("preference_weight")) || bytes.Contains(data, []byte("cleanliness")) {
			t.Fatal(err, string(data))
		}
	}
}
