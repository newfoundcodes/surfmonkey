//go:build !unix

package hostcheck

import "errors"

var errUnsupported = errors.New("not available on this platform")

func statfs(string) (total, free uint64, err error) { return 0, 0, errUnsupported }

func nofile() (soft, hard uint64, err error) { return 0, 0, errUnsupported }
