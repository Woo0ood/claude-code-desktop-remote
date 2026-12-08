package clihost

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"ccdr/internal/sessions"
)

const maxLine = 16 << 20

type command struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint"`
	Builtin      bool   `json:"builtin"`
}

type initialization struct {
	fastStatus
	Models []struct {
		ResolvedModel string `json:"resolvedModel"`
	} `json:"models"`
	Commands []command `json:"commands"`
}

type controlResponse struct {
	ID       string          `json:"request_id"`
	Subtype  string          `json:"subtype"`
	Error    string          `json:"error"`
	Response json.RawMessage `json:"response"`
}

type pendingPermission struct {
	RequestID    string           `json:"requestId"`
	CLIToolUseID string           `json:"cliToolUseId"`
	ToolName     string           `json:"toolName"`
	Input        map[string]any   `json:"input"`
	Suggestions  []map[string]any `json:"suggestions"`
	OnlyOnCard   bool             `json:"onlyOnCard"`
}

type event struct {
	fastStatus
	Type           string                  `json:"type"`
	Subtype        string                  `json:"subtype"`
	UUID           string                  `json:"uuid"`
	SessionID      string                  `json:"session_id"`
	IsReplay       bool                    `json:"isReplay"`
	RequestID      string                  `json:"request_id"`
	Message        json.RawMessage         `json:"message"`
	Response       controlResponse         `json:"response"`
	Model          string                  `json:"model"`
	Mode           string                  `json:"permissionMode"`
	Suggestion     string                  `json:"suggestion"`
	RateLimits     planRates               `json:"rate_limits"`
	RateLimit      *sessions.RateLimitInfo `json:"rate_limit_info"`
	Error          string                  `json:"error"`
	IsAPIError     bool                    `json:"isApiErrorMessage"`
	APIErrorParams struct {
		RateLimit *sessions.RateLimitInfo `json:"rate_limit_info"`
	} `json:"api_error_params"`
	Request struct {
		Subtype     string           `json:"subtype"`
		ToolName    string           `json:"tool_name"`
		ToolUseID   string           `json:"tool_use_id"`
		Input       map[string]any   `json:"input"`
		Suggestions []map[string]any `json:"permission_suggestions"`
	} `json:"request"`
	cliTask
	Tasks []cliTask `json:"tasks"`
	Patch cliTask   `json:"patch"`
	turnSummary
}

func (e event) isModelReply() bool {
	if e.IsAPIError || e.Error != "" {
		return false
	}
	var message struct {
		Model string `json:"model"`
	}
	return json.Unmarshal(e.Message, &message) == nil && message.Model != "" && message.Model != "<synthetic>"
}

type userMessage struct {
	uuid     string
	body     any
	heldOnly bool // After a hard stop, require an explicit Send now.
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func (p *process) write(ctx context.Context, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.stopping() {
		return errors.New("Claude Code process is stopping")
	}
	deadline := time.Now().Add(10 * time.Second)
	if end, ok := ctx.Deadline(); ok && end.Before(deadline) {
		deadline = end
	}
	if err := p.stdin.SetWriteDeadline(deadline); err != nil {
		return err
	}
	_, err = p.stdin.Write(append(data, '\n'))
	if err != nil {
		// A partial line cannot be retried on the same pipe.
		p.stop()
	}
	return err
}

func (p *process) user(ctx context.Context, msg userMessage) error {
	return p.write(ctx, map[string]any{
		"type": "user", "uuid": msg.uuid, "parent_tool_use_id": nil, "session_id": "",
		"message": map[string]any{"role": "user", "content": msg.body},
	})
}

func (p *process) control(ctx context.Context, budget time.Duration, request map[string]any, out any) error {
	raw, err := p.request(ctx, budget, request)
	if err == nil && out != nil {
		err = json.Unmarshal(raw, out)
	}
	return err
}

type controlRejection struct {
	subtype, message string
}

func (e *controlRejection) Error() string {
	return fmt.Sprintf("Claude Code %s: %s", e.subtype, e.message)
}

func (p *process) request(ctx context.Context, budget time.Duration, request map[string]any) (json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	id := uuid()
	reply := make(chan controlResponse, 1)
	p.waitMu.Lock()
	p.waiters[id] = reply
	p.waitMu.Unlock()
	defer func() {
		p.waitMu.Lock()
		delete(p.waiters, id)
		p.waitMu.Unlock()
	}()
	if err := p.write(ctx, map[string]any{"type": "control_request", "request_id": id, "request": request}); err != nil {
		return nil, err
	}
	select {
	case r := <-reply:
		if r.Subtype != "success" {
			subtype, _ := request["subtype"].(string)
			return nil, &controlRejection{subtype, r.Error}
		}
		return r.Response, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.exited:
		return nil, errors.New("Claude Code process exited")
	}
}

func (p *process) reply(r controlResponse) {
	p.waitMu.Lock()
	if waiter := p.waiters[r.ID]; waiter != nil {
		select {
		case waiter <- r:
		default:
		}
	}
	p.waitMu.Unlock()
}

// readLines discards only the oversized line and continues at the next newline.
func readLines(in io.Reader, limit int, visit func([]byte) bool) {
	reader := bufio.NewReader(in)
	var line []byte
	skip := false
	for {
		part, err := reader.ReadSlice('\n')
		if !skip {
			if len(line)+len(part) <= limit {
				line = append(line, part...)
			} else {
				skip = true
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if !skip && len(line) > 0 && !visit(bytes.TrimSpace(line)) {
			return
		}
		line, skip = line[:0], false
		if err != nil {
			return
		}
	}
}
