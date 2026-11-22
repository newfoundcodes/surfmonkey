//go:build unix

package hostcheck

import "golang.org/x/sys/unix"

func nofile() (soft, hard uint64, err error) {
	var lim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_NOFILE, &lim); err != nil {
		return 0, 0, err
	}
	return uint64(lim.Cur), uint64(lim.Max), nil //nolint:unconvert // the fields are int64 on some platforms
}
