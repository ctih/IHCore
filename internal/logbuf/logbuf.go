// Package logbuf keeps recent daemon log lines and recent I/O events in bounded
// in-memory ring buffers, so the web UI can show a live log view ("alarms" =
// error/warn lines) and an "I/O activity" debug trace without reading files off
// the box. Both buffers are safe for concurrent use.
package logbuf

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Line is one captured log line.
type Line struct {
	Seq   uint64    `json:"seq"`
	Time  time.Time `json:"time"`
	Level string    `json:"level"` // "error" | "warn" | "info"
	Text  string    `json:"text"`
}

// Ring is a fixed-capacity ring buffer of log lines; it also implements io.Writer
// so it can be an output of the standard logger.
type Ring struct {
	mu   sync.Mutex
	buf  []Line
	next int
	size int
	seq  uint64
}

// NewRing returns a ring holding up to capacity lines.
func NewRing(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{buf: make([]Line, capacity)}
}

// Write implements io.Writer: the standard logger builds a whole record then
// calls Write once. We split on newlines and store each non-empty line.
func (r *Ring) Write(p []byte) (int, error) {
	for _, ln := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		r.Add(ln)
	}
	return len(p), nil
}

// Add stores one line (inferring a level from its text).
func (r *Ring) Add(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	r.buf[r.next] = Line{Seq: r.seq, Time: time.Now(), Level: levelOf(text), Text: text}
	r.next = (r.next + 1) % len(r.buf)
	if r.size < len(r.buf) {
		r.size++
	}
}

// Lines returns up to the newest n lines in chronological order (oldest first);
// n <= 0 returns all held.
func (r *Ring) Lines(n int) []Line {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= 0 || n > r.size {
		n = r.size
	}
	out := make([]Line, 0, n)
	start := (r.next - r.size + len(r.buf)) % len(r.buf)
	skip := r.size - n
	for i := 0; i < r.size; i++ {
		if i < skip {
			continue
		}
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}

func levelOf(s string) string {
	l := strings.ToLower(s)
	switch {
	case strings.Contains(l, "panic"), strings.Contains(l, "error"),
		strings.Contains(l, "fail"), strings.Contains(l, "alarm"):
		return "error"
	case strings.Contains(l, "warn"):
		return "warn"
	default:
		return "info"
	}
}

// IOEvent is one observed hardware input or output.
type IOEvent struct {
	Seq     uint64    `json:"seq"`
	Time    time.Time `json:"time"`
	Dir     string    `json:"dir"` // "in" | "out"
	Bus     string    `json:"bus"`
	Address string    `json:"address"`
	Value   string    `json:"value"`
}

// IORecorder is a bounded ring of recent I/O events, gated by an enabled flag so
// it costs almost nothing when the operator hasn't turned on I/O debug.
type IORecorder struct {
	enabled atomic.Bool

	mu   sync.Mutex
	buf  []IOEvent
	next int
	size int
	seq  uint64
}

// NewIORecorder returns a recorder holding up to capacity events.
func NewIORecorder(capacity int) *IORecorder {
	if capacity < 1 {
		capacity = 1
	}
	return &IORecorder{buf: make([]IOEvent, capacity)}
}

// SetEnabled turns recording on or off.
func (r *IORecorder) SetEnabled(b bool) { r.enabled.Store(b) }

// Enabled reports whether recording is on.
func (r *IORecorder) Enabled() bool { return r.enabled.Load() }

// Record appends an event when enabled; otherwise it is a cheap no-op.
func (r *IORecorder) Record(dir, bus, address, value string) {
	if !r.enabled.Load() {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seq++
	r.buf[r.next] = IOEvent{Seq: r.seq, Time: time.Now(), Dir: dir, Bus: bus, Address: address, Value: value}
	r.next = (r.next + 1) % len(r.buf)
	if r.size < len(r.buf) {
		r.size++
	}
}

// Events returns up to the newest n events in chronological order (oldest first);
// n <= 0 returns all held.
func (r *IORecorder) Events(n int) []IOEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	if n <= 0 || n > r.size {
		n = r.size
	}
	out := make([]IOEvent, 0, n)
	start := (r.next - r.size + len(r.buf)) % len(r.buf)
	skip := r.size - n
	for i := 0; i < r.size; i++ {
		if i < skip {
			continue
		}
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}
