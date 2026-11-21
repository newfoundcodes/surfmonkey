//go:build !linux && !darwin && !windows

package nativelog

import "errors"

const target = ""

func open(Options) (Sink, error) {
	return nil, errors.New("this platform has no native log sink")
}
