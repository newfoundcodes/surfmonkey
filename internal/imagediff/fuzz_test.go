package imagediff

import "testing"

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0x89, 'P', 'N', 'G'})
	f.Add([]byte("RIFF....WEBP"))
	f.Add([]byte{0xFF, 0xD8, 0xFF})
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		img, _, err := Decode(data)
		if err != nil {
			return
		}
		if img.Bounds().Dx() > 4096 || img.Bounds().Dy() > 4096 {
			return
		}
		if _, _, err := Compare(img, img, Options{}); err != nil {
			t.Fatalf("self compare failed: %v", err)
		}
	})
}
