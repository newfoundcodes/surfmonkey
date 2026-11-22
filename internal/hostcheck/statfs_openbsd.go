//go:build openbsd

package hostcheck

import "golang.org/x/sys/unix"

// statfs reads OpenBSD's struct statfs, whose fields are prefixed with f_.
func statfs(path string) (total, free uint64, err error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.F_bsize)
	return st.F_blocks * bsize, freeBytes(st.F_bavail, bsize), nil
}
