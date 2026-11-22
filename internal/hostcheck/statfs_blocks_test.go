//go:build unix

package hostcheck

import "testing"

func TestFreeBytes(t *testing.T) {
	for _, c := range []struct {
		name   string
		bavail int64
		bsize  uint64
		want   uint64
	}{
		{"blocks times the block size", 1000, 4096, 4096000},
		{"nothing left", 0, 4096, 0},
		// FreeBSD shows a negative count once root has used the reserve.
		{"negative once the reserve is used", -25, 4096, 0},
		{"the most negative count", -1 << 63, 512, 0},
	} {
		if got := freeBytes(c.bavail, c.bsize); got != c.want {
			t.Errorf("%s: freeBytes(%d, %d) = %d, want %d", c.name, c.bavail, c.bsize, got, c.want)
		}
	}
}
