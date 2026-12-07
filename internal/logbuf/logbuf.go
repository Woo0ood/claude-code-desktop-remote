// Package logbuf keeps the newest ccdr log lines in memory for the admin page.
package logbuf

import (
	"bytes"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Line is one log line as the admin page shows it.
type Line struct {
	At    time.Time `json:"at"`
	Level string    `json:"level"` // info, warn or error
	Text  string    `json:"text"`
}

// Buffer is an io.Writer that keeps the newest complete lines.
type Buffer struct {
	mu      sync.Mutex
	lines   []Line
	next    int
	full    bool
	partial []byte
}

func New(capacity int) *Buffer {
	return &Buffer{lines: make([]Line, max(1, capacity))}
}

func (b *Buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	data := append(b.partial, p...)
	for {
		i := bytes.IndexByte(data, '\n')
		if i < 0 {
			break
		}
		b.add(string(data[:i]))
		data = data[i+1:]
	}
	b.partial = append([]byte(nil), data...)
	return len(p), nil
}

func (b *Buffer) add(text string) {
	text = redact(prefix.ReplaceAllString(strings.TrimRight(text, "\r"), ""))
	b.lines[b.next] = Line{At: time.Now(), Level: level(text), Text: text}
	b.next = (b.next + 1) % len(b.lines)
	if b.next == 0 {
		b.full = true
	}
}

// Lines returns the kept lines, oldest first. An empty level or query matches every line.
func (b *Buffer) Lines(level, query string) []Line {
	b.mu.Lock()
	defer b.mu.Unlock()
	ordered := b.lines[:b.next]
	if b.full {
		ordered = append(append([]Line(nil), b.lines[b.next:]...), b.lines[:b.next]...)
	}
	query = strings.ToLower(query)
	out := make([]Line, 0, len(ordered))
	for _, line := range ordered {
		if (level == "" || line.Level == level) && (query == "" || strings.Contains(strings.ToLower(line.Text), query)) {
			out = append(out, line)
		}
	}
	return out
}

func level(text string) string {
	lower := strings.ToLower(text)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "unavailable"):
		return "error"
	case strings.Contains(lower, "warning"):
		return "warn"
	}
	return "info"
}

var (
	// prefix is what log.LstdFlags and the "ccdr: " logger put first; each Line keeps its own time.
	prefix   = regexp.MustCompile(`^(?:ccdr: )?\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2} `)
	pairPath = regexp.MustCompile(`/p/[^\s"']*`)
	query    = regexp.MustCompile(`(/[^\s"'?]*)\?[^\s"']*`)
)

// redact drops what a request path may carry from outside: pairing paths and query strings.
func redact(text string) string {
	text = pairPath.ReplaceAllString(text, "/p/…")
	return query.ReplaceAllString(text, "$1")
}
