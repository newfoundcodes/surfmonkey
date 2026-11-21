package nativelog

import "log/slog"

// eventID is the event identifier of a level in the Windows event log. The
// identifiers stay within 1 to 1000, which the message file of the
// eventcreate command knows, so Event Viewer shows the text of the record
// without a message table of our own; the hundreds leave Event Viewer filters
// such as "200-299" to select a level.
func eventID(level slog.Level) uint32 {
	switch {
	case level < slog.LevelInfo:
		return 100 // debug
	case level < slog.LevelWarn:
		return 200 // info
	case level < slog.LevelError:
		return 300 // warning
	default:
		return 400 // error
	}
}
