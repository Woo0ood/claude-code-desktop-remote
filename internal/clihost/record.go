// Package clihost runs Claude Code sessions and answers ccdr's page scripts.
package clihost

import (
	"encoding/hex"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"

	"ccdr/internal/store"
)

type record struct {
	SessionID        string           `json:"sessionId"`
	CLISessionID     string           `json:"cliSessionId"`
	Title            string           `json:"title"`
	TitleSource      string           `json:"titleSource"`
	CWD              string           `json:"cwd"`
	OriginCWD        string           `json:"originCwd"`
	Model            string           `json:"model"`
	Effort           string           `json:"effort"`
	PermissionMode   string           `json:"permissionMode"`
	CreatedAt        int64            `json:"createdAt"`
	LastActivityAt   int64            `json:"lastActivityAt"`
	IsArchived       bool             `json:"isArchived"`
	CompletedTurns   int              `json:"completedTurns"`
	LastAssistant    string           `json:"lastAssistantUUID"`
	PromptSuggestion string           `json:"promptSuggestion"`
	PostTurnSummary  *turnSummary     `json:"postTurnSummary"`
	AdditionalDirs   []string         `json:"additionalDirectories,omitempty"`
	Imported         bool             `json:"imported,omitempty"`
	ContextWindows   map[string]int64 `json:"contextWindows,omitempty"`
}

type turnSummary struct {
	Turn     string `json:"summarizes_uuid"`
	Category string `json:"status_category"`
	Detail   string `json:"status_detail"`
	Action   string `json:"needs_action"`
	AsksUser bool   `json:"asks_user"`
}

func recordsDir(appDir string) string {
	return filepath.Join(appDir, "claude-code-sessions", "ccdr", "local")
}

func validUUID(id string) bool {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
		return false
	}
	plain := strings.ReplaceAll(id, "-", "")
	_, err := hex.DecodeString(plain)
	return len(plain) == 32 && err == nil
}

func (r record) save(dir string) error {
	if !validUUID(r.CLISessionID) || r.SessionID != "local_"+r.CLISessionID {
		return fmt.Errorf("invalid CLI session identity %q", r.SessionID)
	}
	return store.WriteJSON(filepath.Join(dir, r.SessionID+".json"), r)
}

func loadRecords(dir string, logger *log.Logger) ([]record, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var records []record
	for _, entry := range entries {
		if entry.Type()&fs.ModeType != 0 || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		var r record
		err := store.ReadJSON(filepath.Join(dir, entry.Name()), &r)
		if err != nil || !validUUID(r.CLISessionID) || r.SessionID != "local_"+r.CLISessionID ||
			r.SessionID+".json" != entry.Name() || !filepath.IsAbs(r.CWD) {
			logger.Printf("skip CLI record %s: invalid session record (%v)", entry.Name(), err)
			continue
		}
		records = append(records, r)
	}
	return records, nil
}

func promptTitle(prompt string) string {
	for line := range strings.SplitSeq(prompt, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			runes := []rune(line)
			return string(runes[:min(60, len(runes))])
		}
	}
	return "(untitled)"
}
