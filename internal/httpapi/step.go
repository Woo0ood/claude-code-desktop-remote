package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"unicode/utf16"

	"ccdr/internal/sessions"
)

type stepDetail struct {
	OK     bool            `json:"ok"`
	Name   string          `json:"name"`
	Input  json.RawMessage `json:"input"`
	Output json.RawMessage `json:"output"`
	Cut    bool            `json:"cut"`
	Error  bool            `json:"error"`
	Done   bool            `json:"done"`
	Patch  json.RawMessage `json:"patch"`
	Images int             `json:"images,omitempty"`
	Row    string          `json:"row,omitempty"`
}

func (a *PromptAPI) step(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	file := a.files.openTranscript(w, r, query.Get("id"), false)
	if file == nil {
		return
	}
	defer file.Close()

	detail, err := readStep(r.Context(), file, query.Get("tool"))
	if err != nil {
		apiError(w, http.StatusNotFound, "NO_TRANSCRIPT")
		return
	}
	if detail == nil {
		apiError(w, http.StatusNotFound, "NO_SUCH_STEP")
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, detail)
}

func readStep(ctx context.Context, file *os.File, id string) (*stepDetail, error) {
	if id == "" {
		return nil, nil
	}
	var found bool
	detail := &stepDetail{OK: true, Input: json.RawMessage("{}"), Output: json.RawMessage(`""`)}
	err := walkTranscript(ctx, file, false, func(line []byte) bool {
		if !bytes.Contains(line, []byte("tool_")) {
			return false
		}
		row, ok := sessions.ParseRow(line)
		if !ok {
			return false
		}
		blocks := row.Blocks()
		for i := len(blocks) - 1; i >= 0; i-- {
			switch block := blocks[i]; {
			case block.Type == "tool_use" && block.ID == id:
				detail.Name, found = block.Name, true
				if len(block.Input) > 0 && string(block.Input) != "null" {
					detail.Input = block.Input
				}
				return true
			case !detail.Done && block.Type == "tool_result" && block.ToolUseID == id:
				detail.Done, detail.Error = true, block.IsError
				detail.Output, detail.Cut = clippedJSONText(toolResultText(block.Content), 200000)
				detail.Patch = structuredPatch(line)
				if row.UUID != "" {
					detail.Images = len(row.Pictures())
					if detail.Images > 0 {
						detail.Row = row.UUID
					}
				}
			}
		}
		return false
	})
	if err != nil || !found {
		return nil, err
	}
	return detail, nil
}

func toolResultText(content json.RawMessage) string {
	var text string
	if json.Unmarshal(content, &text) == nil {
		return text
	}
	var blocks []sessions.ContentBlock
	if json.Unmarshal(content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func structuredPatch(line []byte) json.RawMessage {
	var metadata struct {
		ToolUseResult struct{ StructuredPatch json.RawMessage }
	}
	if json.Unmarshal(line, &metadata) != nil {
		return nil
	}
	patch := metadata.ToolUseResult.StructuredPatch
	var hunks []json.RawMessage
	if json.Unmarshal(patch, &hunks) != nil || len(hunks) == 0 {
		return nil
	}
	return patch
}

// A JavaScript slice can end between a surrogate pair. Preserve that single
// code unit as a JSON escape so the client sees the same string and length.
func clippedJSONText(text string, limit int) (json.RawMessage, bool) {
	units := 0
	for i, char := range text {
		if units == limit || char > 0xffff && units == limit-1 {
			value, _ := json.Marshal(text[:i])
			if units < limit {
				hi, _ := utf16.EncodeRune(char)
				value = fmt.Appendf(value[:len(value)-1], `\u%04x"`, hi)
			}
			return value, true
		}
		units++
		if char > 0xffff {
			units++
		}
	}
	value, _ := json.Marshal(text)
	return value, false
}
