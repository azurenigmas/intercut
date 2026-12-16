package platform

import (
	"errors"
	"testing"
)

func TestParseRoom(t *testing.T) {
	tests := []struct {
		name      string
		input     string
		wantPlat  Kind
		wantRoom  string
		wantCanon string
		wantErr   error
	}{
		{
			name:      "huya standard",
			input:     "https://www.huya.com/660000?from=share",
			wantPlat:  Huya,
			wantRoom:  "660000",
			wantCanon: "https://www.huya.com/660000",
		},
		{
			name:      "douyu standard",
			input:     "https://www.douyu.com/99999",
			wantPlat:  Douyu,
			wantRoom:  "99999",
			wantCanon: "https://www.douyu.com/99999",
		},
		{
			name:      "douyu topic rid",
			input:     "https://www.douyu.com/topic/KPL2026?rid=1863767",
			wantPlat:  Douyu,
			wantRoom:  "1863767",
			wantCanon: "https://www.douyu.com/1863767",
		},
		{
			name:      "douyin prefixed room",
			input:     "https://live.douyin.com/k1264861020?from=share",
			wantPlat:  Douyin,
			wantRoom:  "k1264861020",
			wantCanon: "https://live.douyin.com/k1264861020",
		},
		{
			name:      "douyin alias",
			input:     "https://live.douyin.com/dehua66888",
			wantPlat:  Douyin,
			wantRoom:  "dehua66888",
			wantCanon: "https://live.douyin.com/dehua66888",
		},
		{
			name:    "douyin category",
			input:   "https://live.douyin.com/category",
			wantErr: ErrMissingRoomID,
		},
		{
			name:      "douyin live inside share text",
			input:     "正在看KPL二路解说 https://live.douyin.com/80017709309 快来",
			wantPlat:  Douyin,
			wantRoom:  "80017709309",
			wantCanon: "https://live.douyin.com/80017709309",
		},
		{
			name:      "bilibili live standard",
			input:     "https://live.bilibili.com/6?live_from=85001",
			wantPlat:  Bilibili,
			wantRoom:  "6",
			wantCanon: "https://live.bilibili.com/6",
		},
		{
			name:      "bilibili live blanc path",
			input:     "https://live.bilibili.com/blanc/22637261",
			wantPlat:  Bilibili,
			wantRoom:  "22637261",
			wantCanon: "https://live.bilibili.com/22637261",
		},
		{
			name:    "bilibili non-live rejected",
			input:   "https://www.bilibili.com/video/BV1xx411c7mD",
			wantErr: ErrUnsupportedPlatform,
		},
		{
			name:    "xiaohongshu rejected",
			input:   "https://www.xiaohongshu.com/live/123456",
			wantErr: ErrUnsupportedPlatform,
		},
		{
			name:    "no url",
			input:   "just plain text",
			wantErr: ErrNoURL,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseRoom(tc.input)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("err = %v, want %v", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if got.Platform != tc.wantPlat || got.RoomID != tc.wantRoom || got.CanonicalURL != tc.wantCanon {
				t.Fatalf("got %+v, want platform=%s room=%s canon=%s", got, tc.wantPlat, tc.wantRoom, tc.wantCanon)
			}
		})
	}
}
