//go:build darwin

package nativelog

const target = "unified log"

// loggerCommand is the command line route into the unified log.
const loggerCommand = "/usr/bin/logger"

func open(opts Options) (Sink, error) {
	return OpenLogger(loggerCommand, opts.identifier())
}
