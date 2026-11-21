//go:build windows

package nativelog

import (
	"fmt"
	"log/slog"
	"strings"

	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc/eventlog"
)

const target = "Windows Event Log"

// eventLogSource is the name of the event source: the "Source" column of
// Event Viewer. The installer registers it; see packaging/windows.
const eventLogSource = "Surfmonkey"

// maxEventChars is below the 31839 characters ReportEvent accepts in a string.
const maxEventChars = 30000

// eventLog writes to the Application event log.
type eventLog struct {
	log *eventlog.Log
}

func open(opts Options) (Sink, error) {
	source := eventLogSource
	if opts.Identifier != "" && !strings.EqualFold(opts.Identifier, Identifier) {
		source = opts.Identifier
	}
	if opts.Register && !sourceRegistered(source) {
		// Needs elevation: a service running as LocalSystem has it, a
		// terminal usually does not, and then the events are still written,
		// with a note from Event Viewer that the source has no message file.
		_ = eventlog.InstallAsEventCreate(source, eventlog.Info|eventlog.Warning|eventlog.Error)
	}
	l, err := eventlog.Open(source)
	if err != nil {
		return nil, fmt.Errorf("open the event log: %w", err)
	}
	return &eventLog{log: l}, nil
}

// sourceRegistered reports whether the event source has a registry entry.
func sourceRegistered(source string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\EventLog\Application\`+source, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	_ = k.Close()
	return true
}

func (e *eventLog) Name() string {
	return "Windows Event Log (Application, source " + eventLogSource + ")"
}

func (e *eventLog) Close() error { return e.log.Close() }

func (e *eventLog) Write(rec Record) error {
	text := truncate(Line(rec), maxEventChars)
	id := eventID(rec.Level)
	switch {
	case rec.Level >= slog.LevelError:
		return e.log.Error(id, text)
	case rec.Level >= slog.LevelWarn:
		return e.log.Warning(id, text)
	default:
		return e.log.Info(id, text)
	}
}
