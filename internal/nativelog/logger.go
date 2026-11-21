package nativelog

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"sync"
	"time"
)

// maxLoggerLine bounds one line for logger(1), which reads its standard input
// a line at a time and splits what does not fit; the unified log shortens
// messages near 1 KiB anyway.
const maxLoggerLine = 1000

// loggerSink hands records to the logger(1) command, which files them with
// the system log; on macOS that is the unified log. The standard library has
// no way into the unified log without cgo, and logger is the supported
// command line route into it. One logger process runs for each severity, so a
// record keeps its level without a process being started for every line; the
// processes are started on first use and again when one dies.
type loggerSink struct {
	path string
	tag  string
	mu   sync.Mutex
	proc map[string]*loggerProc
	done bool
}

type loggerProc struct {
	stdin io.WriteCloser
	done  chan struct{} // closed once the process has exited
}

// OpenLogger returns a sink that runs the logger command at path with the
// given tag. It fails when path is not an executable file.
func OpenLogger(path, tag string) (Sink, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("the logger command is not available: %w", err)
	}
	if st.IsDir() || st.Mode()&0o111 == 0 {
		return nil, fmt.Errorf("the logger command %s is not executable", path)
	}
	return &loggerSink{path: path, tag: tag, proc: map[string]*loggerProc{}}, nil
}

func (l *loggerSink) Name() string { return "unified log (through " + l.path + ")" }

// loggerPriority names the logger -p value of a level.
func loggerPriority(level slog.Level) string {
	switch {
	case level < slog.LevelInfo:
		return "daemon.debug"
	case level < slog.LevelWarn:
		return "daemon.info"
	case level < slog.LevelError:
		return "daemon.warning"
	default:
		return "daemon.err"
	}
}

func (l *loggerSink) Write(rec Record) error {
	pri := loggerPriority(rec.Level)
	// The tag starts the line as well as being the logger tag, so the records
	// can be told from other messages of logger in the unified log, which
	// shows the process (logger) rather than the tag.
	line := truncate(l.tag+": "+Line(rec), maxLoggerLine) + "\n"
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done {
		return errors.New("logger sink is closed")
	}
	// A process that died shows as a failed write; start a new one once.
	for attempt := 0; attempt < 2; attempt++ {
		p, err := l.process(pri)
		if err != nil {
			return err
		}
		if _, err := io.WriteString(p.stdin, line); err == nil {
			return nil
		}
		l.drop(pri)
	}
	return fmt.Errorf("the logger command %s keeps exiting", l.path)
}

// process returns the running logger of a priority, starting it if needed.
func (l *loggerSink) process(pri string) (*loggerProc, error) {
	if p := l.proc[pri]; p != nil {
		return p, nil
	}
	cmd := exec.Command(l.path, "-t", l.tag, "-p", pri)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", l.path, err)
	}
	p := &loggerProc{stdin: stdin, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(p.done)
	}()
	l.proc[pri] = p
	return p, nil
}

func (l *loggerSink) drop(pri string) {
	if p := l.proc[pri]; p != nil {
		_ = p.stdin.Close()
		delete(l.proc, pri)
	}
}

// Close ends the logger processes: they exit when their input closes, after
// they have filed what they were given. It waits a short while for them.
func (l *loggerSink) Close() error {
	l.mu.Lock()
	l.done = true
	procs := l.proc
	l.proc = map[string]*loggerProc{}
	l.mu.Unlock()
	for _, p := range procs {
		_ = p.stdin.Close()
	}
	timeout := time.After(2 * time.Second)
	for _, p := range procs {
		select {
		case <-p.done:
		case <-timeout:
			return nil
		}
	}
	return nil
}
