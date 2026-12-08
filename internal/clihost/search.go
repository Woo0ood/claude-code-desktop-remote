package clihost

import (
	"context"
	"regexp"
	"time"
	"unicode/utf8"

	"ccdr/internal/sessions"
)

const (
	searchBytesPerSession = 2 << 20
	searchBytesTotal      = 64 << 20
	searchTimeout         = 2 * time.Second
)

type searchHit struct {
	SessionID      string `json:"sessionId"`
	Snippet        string `json:"snippet"`
	LastActivityAt int64  `json:"lastActivityAt"`
}

func (m *Manager) searchSessions(parent context.Context, query string, args []any) ([]searchHit, error) {
	hits := []searchHit{}
	options := struct {
		Limit           int
		IncludeArchived bool
	}{Limit: 30}
	if len(args) > 1 {
		if err := decodeArg(args, 1, &options); err != nil {
			return nil, err
		}
	}
	if utf8.RuneCountInString(query) < 2 {
		return hits, nil
	}
	limit := min(50, max(1, options.Limit))
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(parent, searchTimeout)
	defer cancel()
	m.mu.Lock()
	records := make([]record, 0, len(m.records))
	for _, s := range m.orderedSessions() {
		if !s.record.IsArchived || options.IncludeArchived {
			records = append(records, s.record)
		}
	}
	m.mu.Unlock()
	var remaining int64 = searchBytesTotal
	for _, r := range records {
		if ctx.Err() != nil || remaining <= 0 || len(hits) == limit {
			break
		}
		row := sessions.Session{ID: r.SessionID, CLIID: r.activeCLI(), CWD: r.CWD}
		var snippet string
		read, _ := m.transcripts.ScanTranscriptTail(ctx, row, min(remaining, searchBytesPerSession), func(line []byte) {
			spoken := sessions.TranscriptSpokenText(line)
			if match := pattern.FindStringIndex(spoken); match != nil {
				snippet = searchSnippet(spoken, match[0], match[1])
			}
		})
		remaining -= read
		if snippet != "" {
			hits = append(hits, searchHit{r.SessionID, snippet, r.LastActivityAt})
		}
	}
	return hits, parent.Err()
}

func searchSnippet(text string, start, end int) string {
	left, right := start, end
	for i := 0; i < 80 && left > 0; i++ {
		_, n := utf8.DecodeLastRuneInString(text[:left])
		left -= n
	}
	for i := 0; i < 80 && right < len(text); i++ {
		_, n := utf8.DecodeRuneInString(text[right:])
		right += n
	}
	snippet := text[left:right]
	if left > 0 {
		snippet = "…" + snippet
	}
	if right < len(text) {
		snippet += "…"
	}
	return snippet
}
