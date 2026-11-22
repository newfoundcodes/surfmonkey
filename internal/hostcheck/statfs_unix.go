//go:build unix && !openbsd

package hostcheck

import "golang.org/x/sys/unix"

func statfs(path string) (total, free uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)                                                 //nolint:gosec // Bsize is int64 on some platforms and uint32 or uint64 on others; never negative
	return uint64(st.Blocks) * bsize, freeBytes(int64(st.Bavail), bsize), nil //nolint:gosec,unconvert // Bavail is signed on FreeBSD
}
