package logbuf

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"time"
)

// Entry 是给界面看的一条日志。
type Entry struct {
	Time    string         `json:"time"`
	Level   string         `json:"level"`
	Message string         `json:"message"`
	Attrs   map[string]any `json:"attrs,omitempty"`

	rank slog.Level
}

// Buffer 是一个固定容量的环形日志缓冲，重启即清空。
type Buffer struct {
	mu      sync.RWMutex
	entries []Entry
	cap     int
	next    int
}

func New(capacity int) *Buffer {
	if capacity <= 0 {
		capacity = 500
	}
	return &Buffer{entries: make([]Entry, 0, capacity), cap: capacity}
}

func (b *Buffer) add(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if len(b.entries) < b.cap {
		b.entries = append(b.entries, e)
		return
	}
	b.entries[b.next] = e
	b.next = (b.next + 1) % b.cap
}

// Clear 移除匹配的日志，nil 表示清空整个缓冲。
func (b *Buffer) Clear(match func(Entry) bool) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	size := len(b.entries)
	if match == nil {
		clear(b.entries)
		b.entries = b.entries[:0]
	} else {
		kept := make([]Entry, 0, b.cap)
		for i := range b.entries {
			e := b.entries[(b.next+i)%size]
			if !match(e) {
				kept = append(kept, e)
			}
		}
		b.entries = kept
	}
	b.next = 0
	return size - len(b.entries)
}

// Snapshot 返回不低于是 min 级别的最后 limit 条。
func (b *Buffer) Snapshot(min slog.Level, limit int) []Entry {
	b.mu.RLock()
	defer b.mu.RUnlock()

	if limit <= 0 || limit > len(b.entries) {
		limit = len(b.entries)
	}

	out := make([]Entry, 0, limit)
	// 从后往前收集够数，再反过来，保证顺序是时间正序。
	for i := len(b.entries) - 1; i >= 0 && len(out) < limit; i-- {
		e := b.entries[(b.next+i)%len(b.entries)]
		if e.rank < min {
			continue
		}
		out = append(out, e)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// Handler 把日志同时写到一个 io.Writer（通常是 stdout）和环形缓冲。
type Handler struct {
	inner  slog.Handler
	buffer *Buffer
	attrs  []slog.Attr
}

func NewHandler(w io.Writer, buffer *Buffer, opts *slog.HandlerOptions) *Handler {
	return &Handler{inner: slog.NewJSONHandler(w, opts), buffer: buffer}
}

func (h *Handler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h *Handler) Handle(ctx context.Context, r slog.Record) error {
	attrs := make(map[string]any, len(h.attrs)+r.NumAttrs())
	for _, a := range h.attrs {
		attrs[a.Key] = attrValue(a.Value)
	}
	r.Attrs(func(a slog.Attr) bool {
		attrs[a.Key] = attrValue(a.Value)
		return true
	})

	h.buffer.add(Entry{
		Time:    r.Time.Format(time.RFC3339),
		Level:   r.Level.String(),
		Message: r.Message,
		Attrs:   attrs,
		rank:    r.Level,
	})

	return h.inner.Handle(ctx, r)
}

// attrValue 把 slog 值转成界面能直接显示的值。
// error 必须转成字符串：把它塞进 map[string]any 后，JSON 只会序列化成 {}，
// 页面上就显示成 "[object Object]"，真实报错全丢了。
func attrValue(v slog.Value) any {
	v = v.Resolve()
	if err, ok := v.Any().(error); ok {
		return err.Error()
	}
	return v.Any()
}

func (h *Handler) WithAttrs(attrs []slog.Attr) slog.Handler {
	merged := append(append([]slog.Attr{}, h.attrs...), attrs...)
	return &Handler{inner: h.inner.WithAttrs(attrs), buffer: h.buffer, attrs: merged}
}

func (h *Handler) WithGroup(name string) slog.Handler {
	return &Handler{inner: h.inner.WithGroup(name), buffer: h.buffer, attrs: h.attrs}
}
