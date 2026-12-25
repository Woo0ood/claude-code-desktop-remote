package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"ccdr/internal/pagejs"
)

const (
	missingWindowMarker  = "CCDR_CHAT_WINDOW_UNAVAILABLE"
	pageExpressionPrefix = "(async function(){const wc=process.mainModule.require('electron').webContents.fromId("
	pageExpressionGuard  = ");if(!wc||wc.isDestroyed?.())throw new Error('" + missingWindowMarker + "');"
	pageExpressionBody   = "try{return await wc.executeJavaScript(`"
	pageExpressionEnd    = "`)}catch(err){if((err?.message??err)==='" + missingWindowMarker +
		"')throw new Error('renderer: " + missingWindowMarker + "');throw err}})()"
)

var templateEscapes = strings.NewReplacer(
	"\\", "\\\\",
	"`", "\\`",
	"${", "\\${",
	"\r", "\\r",
)

// InPage wraps renderer JavaScript in the main-process expression used by Electron.
func InPage(wcID int, js string) (string, error) {
	backslashes := 0
	for i := 0; i < len(js); i++ {
		if js[i] == '\\' {
			backslashes++
			continue
		}
		if js[i] == '$' && i+1 < len(js) && js[i+1] == '{' && backslashes%2 == 0 {
			return "", errors.New("page script contains an unescaped template interpolation")
		}
		backslashes = 0
	}
	// Escape the dollar in accepted markers too. Doubling the original backslash
	// alone would expose the marker to interpolation in the outer template.
	return pageExpressionPrefix + strconv.Itoa(wcID) + pageExpressionGuard +
		pageExpressionBody + templateEscapes.Replace(js) + pageExpressionEnd, nil
}

// pageExpressionID extracts the target only from expressions produced by InPage.
func pageExpressionID(expr string) (int, string) {
	body, ok := strings.CutPrefix(expr, pageExpressionPrefix)
	if !ok || !strings.HasSuffix(body, pageExpressionEnd) {
		return 0, ""
	}
	raw, _, ok := strings.Cut(body, pageExpressionGuard+pageExpressionBody)
	if !ok {
		return 0, ""
	}
	id, _ := strconv.Atoi(raw)
	return id, body[len(raw):]
}

func isMissingWindow(err error) bool {
	var evalErr *EvalError
	if !errors.As(err, &evalErr) {
		return false
	}
	var details struct {
		Text      string `json:"text"`
		Exception struct {
			Description string `json:"description"`
		} `json:"exception"`
	}
	if json.Unmarshal(evalErr.Details, &details) != nil {
		return false
	}
	message := details.Text
	if details.Exception.Description != "" {
		message, _, _ = strings.Cut(details.Exception.Description, "\n")
	}
	switch message {
	case missingWindowMarker, "Error: " + missingWindowMarker, "Uncaught (in promise) Error: " + missingWindowMarker:
		return true
	}
	return false
}

func isTransportError(err error) bool {
	return errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNoReply)
}

// ChatID selects the window with the most sidebar rows and initializes its activity hook.
func (c *Conn) ChatID(ctx context.Context) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	s, err := c.getSession(ctx)
	if err != nil {
		return 0, err
	}
	return s.selectChat(ctx, 0, true)
}

// selectChat serializes changes to the session's cached window.
func (s *session) selectChat(ctx context.Context, staleID int, repick bool) (int, error) {
	select {
	case s.chatGate <- struct{}{}:
		defer func() { <-s.chatGate }()
	case <-ctx.Done():
		return 0, unavailable("select chat window", ctx.Err())
	case <-s.done:
		return 0, unavailable("connection closed", s.err)
	}
	if err := s.checkChatContext(ctx); err != nil {
		return 0, err
	}
	cached := int(s.chatID.Load())
	if staleID != 0 {
		if cached == staleID {
			s.chatID.Store(0)
			cached = 0
		}
		if !repick {
			return 0, nil
		}
	}
	if cached != 0 {
		return cached, nil
	}

	id, _, err := s.pickChat(ctx)
	if err != nil {
		return 0, err
	}
	throttle, err := pagejs.Render("disable_background_throttling", id)
	if err != nil {
		return 0, err
	}
	if _, err := s.evaluate(ctx, throttle); isTransportError(err) {
		return 0, err
	}
	if _, err := s.evaluatePage(ctx, id, "activity_hook"); isTransportError(err) || isMissingWindow(err) {
		return 0, err
	}
	if err := s.checkChatContext(ctx); err != nil {
		return 0, err
	}
	s.chatID.Store(int64(id))
	return id, nil
}

// Probe reports the selected chat window and its row count without initializing it.
func (c *Conn) Probe(ctx context.Context) (id, rows int, err error) {
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	target, err := c.Target(ctx)
	if err != nil {
		return 0, 0, err
	}
	return target.Probe(ctx)
}

// Probe selects a chat window on the pinned WebSocket without initializing it.
func (t *Target) Probe(ctx context.Context) (id, rows int, err error) {
	if err := t.check(); err != nil {
		return 0, 0, err
	}
	ctx, cancel := context.WithTimeout(ctx, evalTimeout)
	defer cancel()
	return t.session.pickChat(ctx)
}

func (s *session) pickChat(ctx context.Context) (id, rows int, err error) {
	list, err := pagejs.Render("list_webcontents")
	if err != nil {
		return 0, 0, err
	}
	result, err := s.evaluate(ctx, list)
	if err != nil {
		return 0, 0, err
	}
	var raw string
	if len(result) == 0 {
		return 0, 0, errors.New("no webContents")
	}
	if err := json.Unmarshal(result, &raw); err != nil {
		return 0, 0, fmt.Errorf("decode webContents reply: %w", err)
	}
	if raw == "" {
		return 0, 0, errors.New("no webContents")
	}
	var windows []struct {
		ID  int    `json:"id"`
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(raw), &windows); err != nil {
		return 0, 0, fmt.Errorf("decode webContents list: %w", err)
	}
	var candidates []int
	for _, window := range windows {
		if isChatWindowURL(window.URL) {
			candidates = append(candidates, window.ID)
		}
	}
	if len(candidates) == 0 {
		return 0, 0, errors.New("no chat webContents")
	}

	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := s.waitForSidebar(ctx); err != nil {
				return 0, 0, err
			}
		}
		for _, candidate := range candidates {
			result, err := s.evaluatePage(ctx, candidate, "count_rows")
			if isTransportError(err) {
				return 0, 0, err
			}
			if err != nil {
				continue
			}
			var text string
			if err := json.Unmarshal(result, &text); err != nil {
				continue
			}
			n, err := strconv.Atoi(text)
			if err == nil && n > rows {
				id, rows = candidate, n
			}
		}
		if err := s.checkChatContext(ctx); err != nil {
			return 0, 0, err
		}
		if rows > 0 {
			return id, rows, nil
		}
	}
	return 0, 0, fmt.Errorf("no webContents contains a sidebar (checked %d chat windows)", len(candidates))
}

func (s *session) evaluatePage(ctx context.Context, id int, name string) (json.RawMessage, error) {
	script, err := pagejs.Render(name)
	if err != nil {
		return nil, err
	}
	expr, err := InPage(id, script)
	if err != nil {
		return nil, err
	}
	return s.evaluate(ctx, expr)
}

func (s *session) checkChatContext(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return unavailable("select chat window", ctx.Err())
	case <-s.done:
		return unavailable("connection closed", s.err)
	default:
		return nil
	}
}

func (s *session) waitForSidebar(ctx context.Context) error {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return unavailable("wait for sidebar", ctx.Err())
	case <-s.done:
		return unavailable("connection closed", s.err)
	}
}

// isChatWindowURL reports whether a webContents URL hosts the Claude Code chat
// UI. macOS and claude.ai builds serve it from claude.ai; recent desktop builds
// (including the Windows app) load local sessions from app://localhost/.
func isChatWindowURL(raw string) bool {
	return strings.Contains(raw, "claude"+".ai") || strings.HasPrefix(raw, "app://localhost/")
}
