//go:build openbsd

package guards

import "golang.org/x/sys/unix"

// diskFree reports the bytes available to unprivileged processes and the
// size of the filesystem holding path. OpenBSD's struct statfs prefixes its
// fields with f_.
func diskFree(path string) (free, total uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.F_bsize)
	return freeBytes(st.F_bavail, bsize), st.F_blocks * bsize, nil
}
