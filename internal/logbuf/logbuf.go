// Package logbuf keeps EdgeTAK's most recent log lines in memory, for the
// console's Server log page: a slog handler that passes every record on to
// the real handler and remembers it.
package logbuf

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Entry is one log line.
type Entry struct {
	Seq   uint64    `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"` // DEBUG, INFO, WARN, ERROR
	Msg   string    `json:"msg"`
	Attrs string    `json:"attrs,omitempty"` // key=value pairs, as the text log writes them
}

// Buffer holds the last entries.
type Buffer struct {
	mu      sync.Mutex
	entries []Entry // ring
	next    int
	full    bool
	seq     uint64
	text    bytes.Buffer // formats attributes, under mu
	started time.Time
}

// New keeps the last n entries.
func New(n int) *Buffer {
	return &Buffer{entries: make([]Entry, n), started: time.Now()}
}

// Started is when the buffer was made (when EdgeTAK started logging).
func (b *Buffer) Started() time.Time { return b.started }

// Capacity is how many entries are kept.
func (b *Buffer) Capacity() int { return len(b.entries) }

// Entries returns the kept entries, oldest first.
func (b *Buffer) Entries() []Entry {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.full {
		return append([]Entry(nil), b.entries[:b.next]...)
	}
	return append(append([]Entry(nil), b.entries[b.next:]...), b.entries[:b.next]...)
}

// Handler returns a handler that writes to inner and to the buffer.
func (b *Buffer) Handler(inner slog.Handler) slog.Handler {
	text := slog.NewTextHandler(&b.text, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && (a.Key == slog.TimeKey || a.Key == slog.LevelKey || a.Key == slog.MessageKey) {
				return slog.Attr{}
			}
			return a
		},
	})
	return &handler{b: b, inner: inner, text: text}
}

type handler struct {
	b     *Buffer
	inner slog.Handler
	text  slog.Handler // the same attributes and groups as inner, writing to b.text
}

func (h *handler) Enabled(ctx context.Context, l slog.Level) bool { return h.inner.Enabled(ctx, l) }

func (h *handler) Handle(ctx context.Context, r slog.Record) error {
	err := h.inner.Handle(ctx, r)
	b := h.b
	b.mu.Lock()
	b.text.Reset()
	h.text.Handle(ctx, r)
	b.seq++
	b.entries[b.next] = Entry{Seq: b.seq, Time: r.Time, Level: r.Level.String(), Msg: r.Message, Attrs: strings.TrimSpace(b.text.String())}
	b.next++
	if b.next == len(b.entries) {
		b.next, b.full = 0, true
	}
	b.mu.Unlock()
	return err
}

func (h *handler) WithAttrs(as []slog.Attr) slog.Handler {
	return &handler{b: h.b, inner: h.inner.WithAttrs(as), text: h.text.WithAttrs(as)}
}

func (h *handler) WithGroup(name string) slog.Handler {
	return &handler{b: h.b, inner: h.inner.WithGroup(name), text: h.text.WithGroup(name)}
}
