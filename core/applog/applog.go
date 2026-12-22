// Package applog is StarVault's own log: JSON lines in a few files of
// limited size, in the app's data folder and never in the vault (system
// design §6). It's for whoever looks into a problem; what the user should
// know is in Activity. Secrets are taken out before anything is written.
package applog

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

const (
	// MaxBytes and Keep: 5 files of 10 MB.
	MaxBytes = 10 << 20
	Keep     = 5
	// maxLine cuts a single value that would fill the log on its own.
	maxLine = 4000
)

// File is a log file that starts over when it's full, keeping the last few.
// starvault.log is the newest, then starvault.1.log and so on.
type File struct {
	dir  string
	max  int64
	keep int

	mu   sync.Mutex
	f    *os.File
	size int64
}

// Open opens the log in dir, which it makes if needed.
func Open(dir string, maxBytes int64, keep int) (*File, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	l := &File{dir: dir, max: maxBytes, keep: keep}
	return l, l.open()
}

func (l *File) name(i int) string {
	if i == 0 {
		return filepath.Join(l.dir, "starvault.log")
	}
	return filepath.Join(l.dir, fmt.Sprintf("starvault.%d.log", i))
}

func (l *File) open() error {
	f, err := os.OpenFile(l.name(0), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.f, l.size = f, st.Size()
	return nil
}

// Write appends whole lines, starting a new file first if they don't fit.
func (l *File) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return 0, os.ErrClosed
	}
	if l.size > 0 && l.size+int64(len(b)) > l.max {
		l.rotate()
		if l.f == nil {
			return 0, os.ErrClosed
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}

// rotate moves each file one place back, dropping the oldest. If a file
// can't be moved (another program has it open), the newest one is emptied:
// the log must never grow without limit.
func (l *File) rotate() {
	_ = l.f.Close()
	l.f = nil
	_ = os.Remove(l.name(l.keep - 1))
	for i := l.keep - 2; i >= 0; i-- {
		_ = os.Rename(l.name(i), l.name(i+1))
	}
	if st, err := os.Stat(l.name(0)); err == nil && st.Size() > 0 {
		_ = os.Truncate(l.name(0), 0)
	}
	_ = l.open()
}

// Close closes the file. Writing after it fails quietly.
func (l *File) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	l.f = nil
	return err
}

// Tail returns the last n lines, oldest first, from as many files as needed.
func (l *File) Tail(n int) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for i := 0; i < l.keep && len(out) < n; i++ {
		b, err := os.ReadFile(l.name(i))
		if err != nil {
			break
		}
		lines := strings.Split(string(bytes.TrimRight(b, "\n")), "\n")
		if len(lines) == 1 && lines[0] == "" {
			continue
		}
		if need := n - len(out); len(lines) > need {
			lines = lines[len(lines)-need:]
		}
		out = append(lines, out...)
	}
	return out
}

// New returns a logger that writes JSON lines to w without secrets.
func New(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
			switch a.Value.Kind() {
			case slog.KindTime:
				a.Value = slog.TimeValue(a.Value.Time().UTC())
			case slog.KindString:
				a.Value = slog.StringValue(clean(a.Value.String()))
			case slog.KindAny:
				// An error, or something else that has its own text.
				if _, ok := a.Value.Any().(slog.Level); !ok {
					a.Value = slog.StringValue(clean(fmt.Sprint(a.Value.Any())))
				}
			}
			return a
		},
	}))
}

func clean(s string) string {
	s = Secrets(s) // before the cut, which could leave half a token
	if len(s) > maxLine {
		s = strings.ToValidUTF8(s[:maxLine], "") + "…"
	}
	return s
}

// Lines returns a writer for Go's own log package: each line becomes an
// entry of l.
func Lines(l *slog.Logger) io.Writer { return lineWriter{l} }

type lineWriter struct{ l *slog.Logger }

// The time Go's log package puts first; an entry has its own.
var stamp = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)

func (w lineWriter) Write(b []byte) (int, error) {
	if s := strings.TrimSpace(stamp.ReplaceAllString(string(b), "")); s != "" {
		w.l.Info(s)
	}
	return len(b), nil
}
