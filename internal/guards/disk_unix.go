//go:build unix && !openbsd

package guards

import "golang.org/x/sys/unix"

// diskFree reports the bytes available to unprivileged processes and the
// size of the filesystem holding path.
func diskFree(path string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)                                                 //nolint:gosec // Bsize is int64 on some platforms and uint32 or uint64 on others; never negative
	return freeBytes(int64(st.Bavail), bsize), uint64(st.Blocks) * bsize, nil //nolint:gosec,unconvert // Bavail is signed on FreeBSD
}
