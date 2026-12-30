package platform

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// LogEntry is one recent server message, for an administrator to read.
type LogEntry struct {
	Time    time.Time `json:"time"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
	Detail  string    `json:"detail"`
}

// LogBuffer keeps the newest messages of this process in memory. Nothing is
// written to disk, and a restart empties it.
type LogBuffer struct {
	mu      sync.Mutex
	entries []LogEntry
	next    int
	size    int
}

func NewLogBuffer(size int) *LogBuffer { return &LogBuffer{size: size} }

// Wrap returns a logger that writes where log does and also fills the buffer.
func (b *LogBuffer) Wrap(log *slog.Logger) *slog.Logger {
	return slog.New(&bufferHandler{Handler: log.Handler(), buf: b})
}

// Recent lists messages newest first, at or above level.
func (b *LogBuffer) Recent(level slog.Level, limit int) []LogEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []LogEntry{}
	for i := 0; i < len(b.entries) && len(out) < limit; i++ {
		e := b.entries[(b.next-1-i+2*len(b.entries))%len(b.entries)]
		var l slog.Level
		if l.UnmarshalText([]byte(e.Level)) == nil && l >= level {
			out = append(out, e)
		}
	}
	return out
}
func (b *LogBuffer) add(e LogEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.entries) < b.size {
		b.entries = append(b.entries, e)
		b.next = len(b.entries) % b.size
		return
	}
	b.entries[b.next] = e
	b.next = (b.next + 1) % b.size
}

type bufferHandler struct {
	slog.Handler
	buf    *LogBuffer
	attrs  []string
	prefix string
}

func (h *bufferHandler) Handle(ctx context.Context, r slog.Record) error {
	parts := append([]string{}, h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		parts = append(parts, attrText(h.prefix, a))
		return true
	})
	h.buf.add(LogEntry{Time: r.Time.UTC(), Level: r.Level.String(), Message: r.Message, Detail: strings.Join(parts, "\n")})
	return h.Handler.Handle(ctx, r)
}
func (h *bufferHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	next := *h
	next.Handler = h.Handler.WithAttrs(attrs)
	next.attrs = append([]string{}, h.attrs...)
	for _, a := range attrs {
		next.attrs = append(next.attrs, attrText(h.prefix, a))
	}
	return &next
}
func (h *bufferHandler) WithGroup(name string) slog.Handler {
	next := *h
	next.Handler = h.Handler.WithGroup(name)
	next.prefix = h.prefix + name + "."
	return &next
}

// attrText hides anything named like a credential. Canopy does not log those,
// so this only guards against a future mistake reaching a web page.
func attrText(prefix string, a slog.Attr) string {
	key := strings.ToLower(a.Key)
	for _, word := range []string{"password", "secret", "token", "authorization", "cookie", "apikey", "api_key"} {
		if strings.Contains(key, word) {
			return prefix + a.Key + ": hidden"
		}
	}
	text := a.Value.Resolve().String()
	if len(text) > 2000 {
		text = text[:2000] + "…"
	}
	return prefix + a.Key + ": " + text
}
