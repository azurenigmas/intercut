package platform

import (
	"context"
	"os"
	"testing"
)

func TestPresence(t *testing.T) {
	for _, tt := range []struct {
		k    Kind
		body string
		want Presence
	}{
		{Bilibili, `{"code":0,"data":{"live_status":1}}`, Online},
		{Bilibili, `{"code":0,"data":{"live_status":0}}`, Offline},
		{Bilibili, `{"code":-1,"data":{"live_status":0}}`, Unknown},
		{Douyu, `{"room":{"show_status":2}}`, Offline},
		{Douyu, `{"room":{"show_status":"1"}}`, Online},
		{Huya, `var TT_ROOM_DATA={"isOn":true};`, Online},
		{Huya, `var TT_ROOM_DATA = {"isOn":false};`, Offline},
		{Douyin, `{\"roomStore\":{\"roomInfo\":{\"room\":{\"id_str\":\"123\",\"status\":2}}}}`, Online},
		{Douyin, `{"roomStore":{"roomInfo":{"room":{"status":4}}}}`, Offline},
		{Douyin, `{"recommend":{"status":2}}`, Unknown},
		{Huya, "", Unknown}, {Douyu, "Forbidden", Unknown},
	} {
		if got := roomPresence(tt.k, tt.body); got != tt.want {
			t.Errorf("%s got %d want %d", tt.k, got, tt.want)
		}
	}
}
func TestPublicPresence(t *testing.T) {
	for _, entry := range RoomInputs(os.Getenv("INTERCUT_PRESENCE_ROOMS")) {
		got := CheckRoom(context.Background(), entry.Room)
		t.Log(entry.Room.Platform, got)
		if got == Unknown {
			t.Errorf("%s returned no status", entry.Room.Platform)
		}
	}
}
