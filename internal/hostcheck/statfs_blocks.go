//go:build unix

package hostcheck

// freeBytes is the space unprivileged processes can still use: bavail blocks
// of bsize bytes. FreeBSD and OpenBSD keep that count signed and let it go
// negative once root has used the reserved part of the filesystem, which
// means there is no space left, not 2^64 bytes minus a few.
func freeBytes(bavail int64, bsize uint64) uint64 {
	return uint64(max(bavail, 0)) * bsize
}
