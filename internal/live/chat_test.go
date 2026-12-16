package live

import (
	"reflect"
	"testing"
)

func TestChatRadarRequiresCrossRoomBurst(t *testing.T) {
	var r chatRadar
	for i := int64(0); i < 20; i++ {
		r.add("steady", "", i*2000)
		r.add("steady", "", i*2000)
		r.add("steady", "", i*2000)
	}
	if peaks := r.highlights(20); len(peaks) != 0 {
		t.Fatal(peaks)
	}
	for _, timeMS := range []int64{40100, 40400, 41100, 41800} {
		r.add("a", "", timeMS)
	}
	if !r.add("b", "one", 42100) || r.add("b", "one", 42200) || !r.add("b", "two", 42300) {
		t.Fatal("message ID deduplication failed")
	}
	if peaks := r.highlights(22); len(peaks) != 0 {
		t.Fatal(peaks)
	}
	r.add("b", "three", 42700)
	want := []ChatHighlight{{TimelineMS: 42000, Rooms: []string{"a", "b"}, Messages: 7}}
	if peaks := r.highlights(22); !reflect.DeepEqual(peaks, want) {
		t.Fatalf("got %+v, want %+v", peaks, want)
	}
	if peaks := r.highlights(100); len(peaks) != 0 {
		t.Fatalf("expired events were retained: %+v", peaks)
	}
}
