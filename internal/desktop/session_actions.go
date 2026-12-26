package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"ccdr/internal/cdp"
)

var (
	errNoSuchSession = errors.New("NO_SUCH_SESSION")
	errVerifyFailed  = errors.New("VERIFY_FAILED")
	errArchiveDialog = errors.New("CONFIRM_DIALOG_UNRECOGNISED")
)

const actionReplyTimeout = 3 * time.Second

// SessionActions uses the bridge for halt and the shared window owner for
// archive and rename.
type SessionActions struct {
	writer *Writer
	ui     *UI
}

func NewSessionActions(writer *Writer, ui *UI) *SessionActions {
	return &SessionActions{writer: writer, ui: ui}
}

func (a *SessionActions) Idle() bool { return a.ui.Idle() }

type sessionActionState struct {
	Found, Running, Turn bool
	Title, Missing       string
	Archived             *bool
	SideChat             bool
}

func (a *SessionActions) sessionState(ctx context.Context, id string, list bool) (sessionActionState, error) {
	var state sessionActionState
	capability := "getSession"
	if list {
		capability = ""
	}
	err := a.writer.reader.Read(ctx, capability, "read_halt_state", &state, id, list)
	if err == nil && state.Missing != "" {
		err = &InterfaceUnavailable{Name: state.Missing}
	}
	return state, err
}

func (a *SessionActions) knownSession(ctx context.Context, id string) (sessionActionState, error) {
	state, err := a.sessionState(ctx, id, true)
	var missing *InterfaceUnavailable
	if errors.As(err, &missing) {
		return a.sessionState(ctx, id, false)
	}
	return state, err
}

func (a *SessionActions) Halt(ctx context.Context, id string, hard bool) (unchanged bool, err error) {
	if id == "" {
		return false, errors.New("NO_SESSION_ID")
	}
	if r := a.writer.reader; r.host != nil {
		method := "interrupt"
		if hard {
			method = "stop"
		}
		err := r.hostScript(ctx, method, "ccdr_halt", &unchanged, id, hard)
		return unchanged, err
	}
	before, err := a.sessionState(ctx, id, false)
	if err != nil {
		return false, err
	}
	if !before.Found {
		return false, errNoSuchSession
	}
	if !before.Running && !before.Turn {
		return true, nil
	}
	method := "interrupt"
	if hard {
		method = "stop"
	}
	var raw json.RawMessage
	writeErr := a.writer.Write(ctx, method+"_session", &raw, id)
	result := bridgeOutcome(raw)
	if writeErr != nil && !errors.Is(writeErr, cdp.ErrNoReply) {
		return false, writeErr
	}
	switch result {
	case "missing":
		return false, &InterfaceUnavailable{Name: method}
	case "bridge-error":
		return false, errors.New("BRIDGE_ERROR")
	}

	poll, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for range 20 {
		after, err := a.sessionState(poll, id, false)
		if err == nil && after.Found && !after.Running && !after.Turn {
			return false, nil
		}
		if err != nil && poll.Err() == nil && writeErr == nil {
			return false, err
		}
		if err := waitAction(poll, 200*time.Millisecond); err != nil {
			break
		}
	}
	if writeErr != nil {
		return false, writeErr
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return false, errors.New("STILL_RUNNING")
}

type sessionSidebar struct {
	sidebarControls
	Title       string
	Protections []string
	Archived    bool
	RenameInput bool
	RenameValue string
	Filter      string
	Peers       []string
	Page        windowPage
	Dialogs     []archiveDialog
}

type archiveDialog struct {
	Identity []string `json:"identity"`
	Heading  string   `json:"heading"`
	Text     string   `json:"text"`
	Session  string   `json:"session"`
	Buttons  []string `json:"buttons"`
}

func (w *Window) sessionSidebar(ctx context.Context, id string) (sessionSidebar, error) {
	var state sessionSidebar
	err := w.read(ctx, "read_sidebar_controls", &state, id, true)
	if err == nil && state.Page != w.page {
		w.stopped = ErrWindowChanged
		err = w.stopped
	}
	return state, err
}

func (a *SessionActions) Archive(ctx context.Context, id string, force bool) error {
	if r := a.writer.reader; r.host != nil {
		return r.hostScript(ctx, "", "ccdr_archive", nil, id, force)
	}
	return a.ui.Run(ctx, func(ctx context.Context) error {
		w := WindowFromContext(ctx)
		initial, err := w.sessionSidebar(ctx, id)
		if err != nil {
			return err
		}
		if len(initial.Dialogs) > 0 {
			return errArchiveDialog
		}
		if len(initial.Menus) > 0 {
			return ErrWindowChanged
		}
		found, err := w.RevealRow(ctx, id, "")
		if err != nil {
			return err
		}
		if !found {
			known, err := a.knownSession(ctx, id)
			if err != nil {
				return err
			}
			if known.Archived != nil && *known.Archived {
				return nil
			}
			if !known.Found {
				return errNoSuchSession
			}
			if err := w.AllowAllActivity(ctx); err != nil {
				return err
			}
			// A filter change can render the target on the next update.
			if _, err := w.waitSidebar(ctx, id, 400*time.Millisecond, func(s sidebarControls) bool { return s.RowFound }); err != nil {
				return err
			}
			if found, err = w.RevealRow(ctx, id, ""); err != nil || !found {
				if err != nil {
					return err
				}
				return errNoSuchSession
			}
		}
		return a.archiveRow(ctx, w, id, force)
	})
}

func (a *SessionActions) archiveRow(ctx context.Context, w *Window, id string, force bool) error {
	before, err := w.sessionSidebar(ctx, id)
	if err != nil {
		return err
	}
	switch {
	case !before.RowFound:
		return errNoSuchSession
	case before.Archived:
		return nil
	case len(before.Dialogs) > 0:
		return errArchiveDialog
	case len(before.Protections) > 0 && !force:
		return errors.New("PROTECTED: " + strings.ToLower(strings.Join(before.Protections, ", ")))
	}
	menu, err := w.OpenRowMenu(ctx, id)
	if err != nil {
		return err
	}
	var result string
	if err := a.writer.Write(ctx, "choose_archive", &result, id, menu, force); err != nil {
		return a.reconcileArchive(ctx, w, id, err)
	}
	if err := archiveActionResult(result, "ARCHIVE_NOT_OFFERED"); err != nil || result == "archived" {
		return err
	}
	if err := waitAction(ctx, 1200*time.Millisecond); err != nil {
		return err
	}

	current, err := w.sessionSidebar(ctx, id)
	if err != nil {
		return err
	}
	if current.Archived {
		return nil
	}
	if len(current.Dialogs) > 0 {
		if len(current.Dialogs) != 1 || len(current.Menus) != 0 || !current.RowFound || current.Title != before.Title {
			return errArchiveDialog
		}
		dialog := current.Dialogs[0]
		button := dialog.archiveButton(id, before.Title)
		if button == -1 {
			return errArchiveDialog
		}
		if err := a.writer.Write(ctx, "confirm_archive", &result, id, dialog, button, force); err != nil {
			return a.reconcileArchive(ctx, w, id, err)
		}
		if err := archiveActionResult(result, "CONFIRM_DIALOG_UNRECOGNISED"); err != nil || result == "archived" {
			return err
		}
	}
	if err := waitAction(ctx, 1600*time.Millisecond); err != nil {
		return err
	}
	return a.verifyArchive(ctx, w, id, before)
}

func archiveActionResult(result, unavailable string) error {
	switch {
	case result == "ok" || result == "archived":
		return nil
	case result == "changed":
		return ErrWindowChanged
	case result == "dialog":
		return errArchiveDialog
	case strings.HasPrefix(result, "PROTECTED: "):
		return errors.New(result)
	default:
		return errors.New(unavailable)
	}
}

func (dialog archiveDialog) archiveButton(id, title string) int {
	heading := strings.TrimSuffix(titleKey(dialog.Heading), "?")
	target := titleKey(title)
	if dialog.Session != "" && dialog.Session != id {
		return -1
	}
	specific := target != "" && (heading == "archive "+target || heading == "archive “"+target+"”" || heading == "archive \""+target+"\"")
	switch heading {
	case "archive", "archive session", "archive this session", "archive task", "archive this task":
	default:
		if !specific {
			return -1
		}
	}
	body := titleKey(dialog.Text)
	tied := dialog.Session == id || specific ||
		(target != "" && (strings.Contains(body, "“"+target+"”") || strings.Contains(body, "\""+target+"\"")))
	if !tied {
		return -1
	}
	match := -1
	for i, label := range dialog.Buttons {
		switch titleKey(label) {
		case "archive", "archive session", "archive task", "confirm", "yes", "ok":
		default:
			continue
		}
		if match != -1 {
			return -1
		}
		match = i
	}
	return match
}

func (a *SessionActions) verifyArchive(ctx context.Context, w *Window, id string, before sessionSidebar) error {
	after, err := w.sessionSidebar(ctx, id)
	if err != nil {
		return err
	}
	if after.Archived {
		return nil
	}
	if after.RowFound || len(after.Dialogs) > 0 || len(after.Menus) > 0 {
		return errVerifyFailed
	}
	known, err := a.sessionState(ctx, id, true)
	if known.Archived != nil {
		if *known.Archived {
			return nil
		}
		return errVerifyFailed
	}
	// A missing row only proves removal if the active list is still in the
	// same unfiltered scope, with every other row and group intact.
	var missing *InterfaceUnavailable
	if err != nil && !errors.As(err, &missing) {
		return err
	}
	if !known.Found && strings.EqualFold(before.Filter, "Filter") && after.Filter == before.Filter &&
		slices.Equal(before.Peers, after.Peers) && maps.Equal(before.Groups, after.Groups) {
		return nil
	}
	return errVerifyFailed
}

func (a *SessionActions) reconcileArchive(ctx context.Context, w *Window, id string, writeErr error) error {
	if errors.Is(writeErr, cdp.ErrNoReply) {
		state, err := a.knownSession(ctx, id)
		if err == nil && state.Archived != nil && *state.Archived {
			w.verifiedWrite = true
			return nil
		}
	}
	return writeErr
}

// NormalizeTitle validates the title before it can be used by the window or
// persisted for a later attempt. Desktop's limit is in UTF-16 code units.
func NormalizeTitle(title string) (string, error) {
	normalized := strings.Join(strings.FieldsFunc(title, func(r rune) bool {
		switch r {
		case '\t', '\n', '\v', '\f', '\r', ' ', '\u00A0', '\u1680', '\u2028', '\u2029',
			'\u202F', '\u205F', '\u3000', '\uFEFF':
			return true
		default:
			return r >= '\u2000' && r <= '\u200A'
		}
	}), " ")
	if normalized == "" {
		return "", errors.New("EMPTY_TITLE")
	}
	units := 0
	for _, r := range normalized {
		units++
		if r > 0xffff {
			units++
		}
	}
	if units > 200 {
		return "", errors.New("TITLE_TOO_LONG")
	}
	return normalized, nil
}

func titleKey(title string) string {
	title = strings.Map(func(r rune) rune {
		if r >= '\u200B' && r <= '\u200D' || r >= '\uE000' && r <= '\uF8FF' {
			return -1
		}
		switch r {
		case '\uFEFF', '\u00AD', '\u2060':
			return -1
		}
		return r
	}, title)
	return strings.ToLower(strings.Join(strings.Fields(title), " "))
}

func (a *SessionActions) Rename(ctx context.Context, id, title string) error {
	return a.ReplayRename(ctx, id, title, nil, nil)
}

// ReplayRename persists the queue's in-flight marker just before a rename
// can change the title. The marker may veto an expired or superseded entry.
func (a *SessionActions) ReplayRename(ctx context.Context, id, title string, expectedTitle *string, beforeCommit func() error) error {
	title, err := NormalizeTitle(title)
	if err != nil {
		return err
	}
	if r := a.writer.reader; r.host != nil {
		before, err := a.sessionState(ctx, id, false)
		if err != nil {
			return err
		}
		switch {
		case !before.Found:
			return errNoSuchSession
		case titleKey(before.Title) == titleKey(title):
			return nil
		case expectedTitle != nil && titleKey(before.Title) != titleKey(*expectedTitle):
			return ErrWindowChanged
		}
		if beforeCommit != nil {
			if err := beforeCommit(); err != nil {
				return err
			}
		}
		return r.hostScript(ctx, "", "ccdr_rename", nil, id, title, before.Title)
	}
	// A side chat is no row of the sidebar, so the rename menu cannot reach it. Claude keeps its name on the
	// session record; updateSession writes it there the way the desktop's own rename does.
	if state, err := a.sessionState(ctx, id, false); err == nil && state.Found && state.SideChat {
		return a.renameSideChat(ctx, id, title, state.Title, expectedTitle, beforeCommit)
	}
	return a.ui.Run(ctx, func(ctx context.Context) error {
		w := WindowFromContext(ctx)
		before, err := w.sessionSidebar(ctx, id)
		if err != nil {
			return err
		}
		if !before.RowFound {
			known, err := a.sessionState(ctx, id, false)
			if err == nil && known.Found && titleKey(known.Title) == titleKey(title) {
				return nil
			}
			if len(before.Dialogs) != 0 || len(before.Menus) != 0 {
				return ErrWindowChanged
			}
			found, err := w.RevealRow(ctx, id, "")
			if err != nil {
				return err
			}
			if !found {
				return errNoSuchSession
			}
			before, err = w.sessionSidebar(ctx, id)
			if err != nil {
				return err
			}
		}
		switch {
		case !before.RowFound:
			return errNoSuchSession
		case titleKey(before.Title) == titleKey(title):
			return nil
		case expectedTitle != nil && titleKey(before.Title) != titleKey(*expectedTitle):
			return ErrWindowChanged
		case before.RenameInput || len(before.Dialogs) > 0 || len(before.Menus) > 0:
			return ErrWindowChanged
		}

		menu, err := w.OpenRowMenu(ctx, id)
		if err != nil {
			return err
		}
		var accepted bool
		if err := a.writer.Write(ctx, "choose_rename", &accepted, id, menu); err != nil {
			return err
		}
		if !accepted {
			return errors.New("RENAME_UNAVAILABLE")
		}
		for range 12 {
			if err := waitAction(ctx, 250*time.Millisecond); err != nil {
				return err
			}
			current, err := w.sessionSidebar(ctx, id)
			if err != nil {
				return err
			}
			if current.RenameInput {
				if titleKey(current.RenameValue) != titleKey(before.Title) {
					return ErrWindowChanged
				}
				if beforeCommit != nil {
					if err := beforeCommit(); err != nil {
						return err
					}
				}
				return a.commitRename(ctx, w, id, current.RenameValue, title)
			}
		}
		return errors.New("NO_RENAME_INPUT")
	})
}

// renameSideChat writes a side chat's name through the session record, then reads it back. It does not
// wait for the window to be idle: the call is the API rename, not the sidebar's rename box.
func (a *SessionActions) renameSideChat(ctx context.Context, id, title, current string, expectedTitle *string, beforeCommit func() error) error {
	switch {
	case titleKey(current) == titleKey(title):
		return nil
	case expectedTitle != nil && titleKey(current) != titleKey(*expectedTitle):
		return ErrWindowChanged
	}
	if beforeCommit != nil {
		if err := beforeCommit(); err != nil {
			return err
		}
	}
	var updated bool
	if err := a.writer.Write(ctx, "set_session_title", &updated, id, title); err != nil {
		return err
	}
	if !updated {
		return errors.New("RENAME_UNAVAILABLE")
	}
	for attempt := range 5 {
		if attempt > 0 {
			if err := waitAction(ctx, 300*time.Millisecond); err != nil {
				return err
			}
		}
		if after, err := a.sessionState(ctx, id, false); err == nil && after.Found && titleKey(after.Title) == titleKey(title) {
			return nil
		}
	}
	return errVerifyFailed
}

func (a *SessionActions) commitRename(ctx context.Context, w *Window, id, previous, title string) error {
	var committed bool
	err := a.writer.Write(ctx, "commit_rename", &committed, id, previous, title)
	if errors.Is(err, cdp.ErrNoReply) {
		state, readErr := a.sessionState(ctx, id, false)
		if readErr == nil && state.Found && titleKey(state.Title) == titleKey(title) {
			w.verifiedWrite = true
			return nil
		}
	}
	if err != nil {
		return err
	}
	if !committed {
		return errors.New("RENAME_FAILED")
	}

	delay := 1600 * time.Millisecond
	for range 4 {
		if err := waitAction(ctx, delay); err != nil {
			return err
		}
		after, err := w.sessionSidebar(ctx, id)
		if err != nil {
			return err
		}
		if after.RowFound && !after.RenameInput && titleKey(after.Title) == titleKey(title) {
			return nil
		}
		delay = 700 * time.Millisecond
	}
	// Do not leave the box open with our text in it: it would block the next rename.
	if after, err := w.sessionSidebar(ctx, id); err == nil && after.RenameInput && after.RenameValue == title {
		var cancelled bool
		_ = a.writer.Write(ctx, "cancel_rename", &cancelled, id, title)
	}
	return errVerifyFailed
}

func waitAction(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// bridgeOutcome reads a bridge script's answer: "ok", "missing" or "bridge-error". The stop script answers with
// that string; the interrupt script (shared with sending) answers {ok}, {missing} or {threw}.
func bridgeOutcome(raw json.RawMessage) string {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var obj struct {
		OK      bool `json:"ok"`
		Missing any  `json:"missing"`
		Threw   bool `json:"threw"`
	}
	if json.Unmarshal(raw, &obj) != nil {
		return ""
	}
	switch {
	case obj.Missing != nil:
		return "missing"
	case obj.Threw:
		return "bridge-error"
	case obj.OK:
		return "ok"
	}
	return ""
}
