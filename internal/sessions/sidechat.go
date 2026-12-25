package sessions

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"time"
)

type promptKey struct {
	path  string
	since int64
}

type promptEntry struct {
	text           string
	size, modified int64
}

// FirstPrompt returns the first thing the person wrote in a side chat: the earliest user prompt the
// child appended after it was forked off its parent. The parent history it copied predates CreatedAt.
// Once found, the prompt is kept: later rows never change who spoke first.
func (s *Store) FirstPrompt(row Session) string {
	if row.CreatedAt <= 0 {
		return ""
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := promptKey{path, row.CreatedAt}
	size, modified := info.Size(), info.ModTime().UnixNano()
	s.promptMu.Lock()
	cached, hit := s.prompts[key]
	s.promptMu.Unlock()
	if hit && (cached.text != "" || cached.size == size && cached.modified == modified) {
		return cached.text
	}
	text := firstPromptAfter(path, row.CreatedAt)
	s.promptMu.Lock()
	if s.prompts == nil {
		s.prompts = make(map[promptKey]promptEntry)
	}
	s.prompts[key] = promptEntry{text: text, size: size, modified: modified}
	s.promptMu.Unlock()
	return text
}

// firstPromptAfter walks the transcript backwards from its end and returns the earliest user prompt
// written at or after sinceMs. Copied parent rows all predate the fork, so the walk stops at the first.
func firstPromptAfter(path string, sinceMs int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return ""
	}
	size := info.Size()
	found := ""
	for window := int64(64 << 10); ; window *= 4 {
		start := max(0, size-window)
		buf := make([]byte, size-start)
		if _, err := f.ReadAt(buf, start); err != nil {
			return found
		}
		if start > 0 {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				if window >= size {
					return found
				}
				continue
			}
			buf = buf[nl+1:]
		}
		lines := bytes.Split(buf, []byte{'\n'})
		for i := len(lines) - 1; i >= 0; i-- {
			if len(lines[i]) == 0 || lines[i][0] != '{' {
				continue
			}
			var row struct {
				Type, Timestamp string
			}
			if json.Unmarshal(lines[i], &row) != nil || row.Timestamp == "" {
				continue // a row still being written or a cut fragment
			}
			at, err := time.Parse(time.RFC3339Nano, row.Timestamp)
			if err != nil {
				continue
			}
			if at.UnixMilli() < sinceMs {
				return found
			}
			if row.Type != "user" {
				continue
			}
			if text := strings.TrimSpace(TranscriptSpokenText(lines[i])); text != "" {
				found = text
			}
		}
		if start == 0 || window >= size {
			return found
		}
	}
}

// SideChatHasMessages reports whether a side chat has written a turn of its own. A side
// chat only opened holds nothing but the parent history its fork copied, whose rows all
// predate the child's creation.
func (s *Store) SideChatHasMessages(row Session) bool {
	if row.CreatedAt <= 0 {
		return true
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return false
	}
	return transcriptTurnsAfter(path, row.CreatedAt)
}

// transcriptTurnsAfter reads the transcript's end until it finds the last user or assistant
// row: own rows are appended after the copied history, so that row settles whether any turn ran.
func transcriptTurnsAfter(path string, sinceMs int64) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return false
	}
	size := info.Size()
	for window := int64(32 << 10); ; window *= 4 {
		start := max(0, size-window)
		buf := make([]byte, size-start)
		if _, err := f.ReadAt(buf, start); err != nil {
			return false
		}
		if start > 0 {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				if window >= size {
					return false
				}
				continue
			}
			buf = buf[nl+1:]
		}
		lines := bytes.Split(buf, []byte{'\n'})
		for i := len(lines) - 1; i >= 0; i-- {
			if len(lines[i]) == 0 || lines[i][0] != '{' {
				continue
			}
			var row struct {
				Type, Timestamp string
			}
			if json.Unmarshal(lines[i], &row) != nil {
				continue // a row still being written or a cut fragment
			}
			if row.Type != "user" && row.Type != "assistant" {
				continue
			}
			at, err := time.Parse(time.RFC3339Nano, row.Timestamp)
			if err != nil {
				continue
			}
			return at.UnixMilli() >= sinceMs
		}
		if start == 0 || window >= size {
			return false
		}
	}
}
