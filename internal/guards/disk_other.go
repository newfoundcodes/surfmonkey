//go:build !unix && !windows

package guards

import "errors"

func diskFree(string) (uint64, uint64, error) {
	return 0, 0, errors.New("free disk space is not available on this platform")
}
