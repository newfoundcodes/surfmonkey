//go:build unix

package hostcheck

import "golang.org/x/sys/unix"

func statfs(path string) (total, free uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)                                        //nolint:gosec // Bsize is int64 on some platforms and uint32 on others; never negative
	return uint64(st.Blocks) * bsize, uint64(st.Bavail) * bsize, nil //nolint:unconvert // same
}

func nofile() (soft, hard uint64, err error) {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil {
		return 0, 0, err
	}
	return uint64(lim.Cur), uint64(lim.Max), nil //nolint:unconvert // the fields are int64 on some platforms
}
