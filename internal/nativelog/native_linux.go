//go:build linux

package nativelog

const target = "journald"

func open(opts Options) (Sink, error) {
	sink, err := OpenJournald(JournaldSocket, opts.identifier())
	if err != nil {
		return nil, err
	}
	return sink, nil
}
