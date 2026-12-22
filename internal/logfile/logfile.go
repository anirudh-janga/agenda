// Package logfile keeps the server's log next to the database, so that the UI
// can show it whichever process is serving.
package logfile

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	// maxSize is when a file is set aside for a new one. One old file is kept.
	maxSize = 5 << 20
	// tailSize is how much of the end of a file Read looks at.
	tailSize = 128 << 10
)

// Path is where the log of a database is.
func Path(database string) string {
	return strings.TrimSuffix(database, filepath.Ext(database)) + ".log"
}

func old(path string) string { return path + ".1" }

// File is a log being written. It is safe for concurrent use.
type File struct {
	path string
	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens the log at path for adding to its end.
func Open(path string) (*File, error) {
	l := &File{path: path}
	return l, l.open()
}

func (l *File) open() error {
	// Errors can quote plans, so only the owner may read the file.
	f, err := os.OpenFile(l.path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, info.Size()
	return nil
}

// Write adds one record.
func (l *File) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size > 0 && l.size+int64(len(b)) > maxSize {
		// If this fails, a file that is too long is better than no log.
		full := l.f
		os.Rename(l.path, old(l.path))
		if l.open() == nil {
			full.Close()
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}

func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.f.Close()
}

// Attr is one detail of an entry.
type Attr struct{ Key, Value string }

// Entry is one record of the log.
type Entry struct {
	Raw     string // the line in the file
	Time    time.Time
	Level   slog.Level
	Message string
	Attrs   []Attr // in the order they were written
}

// Read returns up to limit of the latest entries, newest first. A log that
// does not exist yet is empty.
func Read(path string, limit int) ([]Entry, error) {
	var entries []Entry
	for _, p := range []string{path, old(path)} {
		b, err := tail(p)
		if err != nil {
			return nil, err
		}
		lines := bytes.Split(b, []byte("\n"))
		for i := len(lines) - 1; i >= 0; i-- {
			if len(entries) == limit {
				return entries, nil
			}
			if e, err := parse(lines[i]); err == nil { // else cut off, or not ours
				entries = append(entries, e)
			}
		}
		if len(b) == tailSize {
			break // what is older is not next to these
		}
	}
	return entries, nil
}

func tail(path string) ([]byte, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return io.ReadAll(io.NewSectionReader(f, max(0, info.Size()-tailSize), tailSize))
}

// parse reads a line that slog's JSON handler wrote. It goes token by token
// because a map would lose the order.
func parse(line []byte) (Entry, error) {
	e := Entry{Raw: string(line)}
	d := json.NewDecoder(bytes.NewReader(line))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return e, errors.New("not a record")
	}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return e, err
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return e, err
		}
		value := string(raw)
		var s string
		if json.Unmarshal(raw, &s) == nil {
			value = s
		}
		switch key {
		case slog.TimeKey:
			e.Time, err = time.Parse(time.RFC3339Nano, value)
		case slog.LevelKey:
			err = e.Level.UnmarshalText([]byte(value))
		case slog.MessageKey:
			e.Message = value
		default:
			e.Attrs = append(e.Attrs, Attr{fmt.Sprint(key), value})
		}
		if err != nil {
			return e, err
		}
	}
	_, err := d.Token() // the closing brace, missing when the line was cut off
	return e, err
}
