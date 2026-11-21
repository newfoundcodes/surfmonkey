package nativelog

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
)

// JournaldSocket is where journald listens for native-protocol messages.
const JournaldSocket = "/run/systemd/journal/socket"

const (
	// journaldMaxDatagram bounds one datagram. Unix datagrams are limited by
	// the send buffer (about 208 KiB by default); longer records are shortened.
	journaldMaxDatagram = 128 << 10
	journaldMaxMessage  = 32 << 10
	journaldMaxValue    = 16 << 10
)

// journald writes records to systemd-journald with its native protocol, which
// keeps every attribute as a field of its own.
type journald struct {
	socket string
	ident  string
	mu     sync.Mutex
	conn   *net.UnixConn // nil while journald could not be reached
	closed bool
}

// OpenJournald connects to the journald socket. ident becomes
// SYSLOG_IDENTIFIER, what journalctl -t selects.
func OpenJournald(socket, ident string) (Sink, error) {
	j := &journald{socket: socket, ident: ident}
	conn, err := j.dial()
	if err != nil {
		return nil, err
	}
	j.conn = conn
	return j, nil
}

func (j *journald) dial() (*net.UnixConn, error) {
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: j.socket, Net: "unixgram"})
	if err != nil {
		return nil, fmt.Errorf("journald is not reachable at %s: %w", j.socket, err)
	}
	return conn, nil
}

func (j *journald) Name() string { return "journald (" + j.socket + ")" }

func (j *journald) Close() error {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	if j.conn == nil {
		return nil
	}
	err := j.conn.Close()
	j.conn = nil
	return err
}

// Write sends the record. journald replacing its socket (a restart) leaves
// the connection refused; a new connection is made then, and again on the
// next record while journald stays away, so logging resumes by itself.
func (j *journald) Write(rec Record) error {
	data := journaldDatagram(rec, j.ident)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed {
		return errors.New("journald sink is closed")
	}
	if j.conn != nil {
		if _, err := j.conn.Write(data); err == nil {
			return nil
		}
		_ = j.conn.Close()
		j.conn = nil
	}
	conn, err := j.dial()
	if err != nil {
		return err
	}
	j.conn = conn
	if _, err := conn.Write(data); err != nil {
		return fmt.Errorf("write to journald: %w", err)
	}
	return nil
}

// journaldPriority maps a level to a syslog priority.
func journaldPriority(l slog.Level) int {
	switch {
	case l < slog.LevelInfo:
		return 7 // debug
	case l < slog.LevelWarn:
		return 6 // info
	case l < slog.LevelError:
		return 4 // warning
	default:
		return 3 // err
	}
}

// reservedFields are written by the sink itself.
var reservedFields = map[string]bool{
	"MESSAGE": true, "PRIORITY": true, "SYSLOG_IDENTIFIER": true, "SYSLOG_PID": true,
	"CODE_FILE": true, "CODE_LINE": true, "CODE_FUNC": true, "MESSAGE_ID": true,
}

// journaldField turns an attribute key into a field name: upper case ASCII
// letters, digits and underscores, with an underscore where camelCase or a
// separator splits words (requestId and http.requestId become REQUEST_ID and
// HTTP_REQUEST_ID), not starting with an underscore (those are the journal's
// own) or a digit, at most 64 characters, and not one of the fields the sink
// writes.
func journaldField(key string) string {
	var b strings.Builder
	var prev rune
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r - 'a' + 'A')
		case r >= 'A' && r <= 'Z':
			if (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') {
				b.WriteByte('_')
			}
			b.WriteRune(r)
		case r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		prev = r
	}
	name := strings.TrimLeft(b.String(), "_")
	switch {
	case name == "":
		name = "ATTR"
	case name[0] >= '0' && name[0] <= '9':
		name = "ATTR_" + name
	}
	if reservedFields[name] {
		name = "ATTR_" + name
	}
	if len(name) > 64 {
		name = name[:64]
	}
	return name
}

// journaldDatagram encodes a record in the journal's native protocol:
// NAME=value lines, and for a value with a line break NAME, a newline, the
// length as 64 bits little endian, the value and a newline.
func journaldDatagram(rec Record, ident string) []byte {
	var buf bytes.Buffer
	put := func(name, value string) {
		if strings.ContainsRune(value, '\n') {
			buf.WriteString(name)
			buf.WriteByte('\n')
			_ = binary.Write(&buf, binary.LittleEndian, uint64(len(value)))
			buf.WriteString(value)
			buf.WriteByte('\n')
			return
		}
		buf.WriteString(name)
		buf.WriteByte('=')
		buf.WriteString(value)
		buf.WriteByte('\n')
	}
	put("MESSAGE", truncate(rec.Message, journaldMaxMessage))
	put("PRIORITY", strconv.Itoa(journaldPriority(rec.Level)))
	put("SYSLOG_IDENTIFIER", ident)
	if rec.Source != nil {
		put("CODE_FILE", rec.Source.File)
		put("CODE_LINE", strconv.Itoa(rec.Source.Line))
		put("CODE_FUNC", rec.Source.Function)
	}
	for i, f := range rec.Fields {
		name := journaldField(f.Key)
		value := truncate(f.Value, journaldMaxValue)
		if buf.Len()+len(name)+len(value)+16 > journaldMaxDatagram {
			put("TRUNCATED_FIELDS", strconv.Itoa(len(rec.Fields)-i))
			break
		}
		put(name, value)
	}
	return buf.Bytes()
}
