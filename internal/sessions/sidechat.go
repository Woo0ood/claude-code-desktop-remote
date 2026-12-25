package sessions

import (
	"bytes"
	"encoding/json"
	"os"
	"time"
)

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
