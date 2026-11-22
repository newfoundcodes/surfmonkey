package browser

import "testing"

func TestVideoType(t *testing.T) {
	mp4 := []byte{0x00, 0x00, 0x00, 0x24, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0x00, 0x00, 0x02, 0x00}
	webm := []byte{0x1a, 0x45, 0xdf, 0xa3, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x1f}
	tests := []struct {
		name          string
		data          []byte
		wantType, ext string
	}{
		{"mp4 as recent Chrome writes it", mp4, "video/mp4", "mp4"},
		{"webm", webm, "video/webm", "webm"},
		{"too short to tell keeps the old label", []byte{0, 0, 0, 0x24, 'f', 't', 'y'}, "video/webm", "webm"},
		{"empty keeps the old label", nil, "video/webm", "webm"},
		{"unrecognised keeps the old label", []byte("not a video at all"), "video/webm", "webm"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotType, gotExt := videoType(tt.data)
			if gotType != tt.wantType || gotExt != tt.ext {
				t.Fatalf("videoType = %q, %q; want %q, %q", gotType, gotExt, tt.wantType, tt.ext)
			}
		})
	}
}
