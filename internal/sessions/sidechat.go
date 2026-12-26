package sessions

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"time"
)

// transcriptChunk is how many bytes a backwards transcript walk reads at a time.
const transcriptChunk = int64(64 << 10)

type promptKey struct {
	path  string
	since int64
}

type promptEntry struct {
	text           string
	size, modified int64
}

type turnsEntry struct {
	has            bool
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
	s.sideMu.Lock()
	cached, hit := s.prompts[key]
	s.sideMu.Unlock()
	if hit && (cached.text != "" || cached.size == size && cached.modified == modified) {
		return cached.text
	}
	text := firstPromptAfter(path, row.CreatedAt)
	s.sideMu.Lock()
	if s.prompts == nil {
		s.prompts = make(map[promptKey]promptEntry)
	}
	s.prompts[key] = promptEntry{text: text, size: size, modified: modified}
	s.sideMu.Unlock()
	return text
}

// SideChatHasMessages reports whether a side chat has written a turn of its own. A side
// chat only opened holds nothing but the parent history its fork copied, whose rows all
// predate the child's creation. The answer is cached by file size and mtime because the
// session lists ask for every side chat on each refresh; once true it stays true, since
// later rows are only ever appended.
func (s *Store) SideChatHasMessages(row Session) bool {
	if row.CreatedAt <= 0 {
		return true
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	key := promptKey{path, row.CreatedAt}
	size, modified := info.Size(), info.ModTime().UnixNano()
	s.sideMu.Lock()
	cached, hit := s.turns[key]
	s.sideMu.Unlock()
	if hit && (cached.has || cached.size == size && cached.modified == modified) {
		return cached.has
	}
	has := transcriptTurnsAfter(path, row.CreatedAt)
	s.sideMu.Lock()
	if s.turns == nil {
		s.turns = make(map[promptKey]turnsEntry)
	}
	s.turns[key] = turnsEntry{has: has, size: size, modified: modified}
	s.sideMu.Unlock()
	return has
}

// walkLinesBackward calls visit with the transcript's lines from the last one to the first until
// visit returns false. It reads fixed-size chunks from the end and carries the part of a line cut
// by a chunk boundary, so memory holds about one chunk plus one line however large the file is.
func walkLinesBackward(f *os.File, size int64, visit func(line []byte) bool) {
	var pending []byte // the right-hand part of a line whose head is in a chunk still to be read
	for end := size; end > 0; {
		start := max(0, end-transcriptChunk)
		buf := make([]byte, end-start)
		if _, err := f.ReadAt(buf, start); err != nil {
			return
		}
		end = start
		for len(buf) > 0 {
			nl := bytes.LastIndexByte(buf, '\n')
			if nl < 0 {
				break // a line longer than a chunk: keep reading it from the left
			}
			line := buf[nl+1:]
			buf = buf[:nl]
			if pending != nil {
				full := make([]byte, 0, len(line)+len(pending))
				line = append(append(full, line...), pending...)
				pending = nil
			} else if len(line) == 0 {
				continue // the newline that ends the previous line
			}
			if !visit(line) {
				return
			}
		}
		if len(buf) > 0 {
			next := make([]byte, 0, len(buf)+len(pending))
			pending = append(append(next, buf...), pending...)
		}
	}
	if pending != nil {
		visit(pending)
	}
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
	found := ""
	walkLinesBackward(f, info.Size(), func(line []byte) bool {
		if len(line) == 0 || line[0] != '{' {
			return true
		}
		var row struct {
			Type, Timestamp string
		}
		if json.Unmarshal(line, &row) != nil || row.Timestamp == "" {
			return true // a row still being written or a cut fragment
		}
		at, err := time.Parse(time.RFC3339Nano, row.Timestamp)
		if err != nil {
			return true
		}
		if at.UnixMilli() < sinceMs {
			return false
		}
		if row.Type == "user" {
			if text := strings.TrimSpace(TranscriptSpokenText(line)); text != "" {
				found = text
			}
		}
		return true
	})
	return found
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
	has := false
	walkLinesBackward(f, info.Size(), func(line []byte) bool {
		if len(line) == 0 || line[0] != '{' {
			return true
		}
		var row struct {
			Type, Timestamp string
		}
		if json.Unmarshal(line, &row) != nil {
			return true // a row still being written or a cut fragment
		}
		if row.Type != "user" && row.Type != "assistant" {
			return true
		}
		at, err := time.Parse(time.RFC3339Nano, row.Timestamp)
		if err != nil {
			return true
		}
		has = at.UnixMilli() >= sinceMs
		return false
	})
	return has
}
