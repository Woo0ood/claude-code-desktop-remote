package clihost

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"ccdr/internal/sessions"
)

type contextUsage struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"`
}

func (m *Manager) contextUsage(ctx context.Context, id string) (*contextUsage, error) {
	m.mu.Lock()
	s := m.records[id]
	var r record
	if s != nil {
		r = s.record
	}
	m.mu.Unlock()
	if len(r.ContextWindows) == 0 {
		return nil, nil
	}
	row := sessions.Session{ID: id, CLIID: r.CLISessionID, CWD: r.CWD}
	var result *contextUsage
	err := m.transcripts.VisitTranscriptTail(ctx, row, maxLine, func(line []byte) {
		var row struct {
			sessions.TranscriptRow
			IsSidechain bool
		}
		if json.Unmarshal(line, &row) != nil || row.Type != "assistant" || row.IsSidechain ||
			row.Message == nil || row.Message.Usage == nil || row.Message.Model == "<synthetic>" {
			return
		}
		result = nil
		u := row.Message.Usage
		if limit := r.ContextWindows[row.Message.Model]; limit > 0 && u.Input >= 0 &&
			u.Read >= 0 && u.Creation >= 0 && u.Output >= 0 {
			result = &contextUsage{Used: u.Input + u.Read + u.Creation + u.Output, Limit: limit}
		}
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return result, err
}
