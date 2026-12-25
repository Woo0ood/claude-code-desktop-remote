package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/pagejs"
)

type writeScript struct {
	capability string
	main       bool
	window     bool
	dialog     bool
	timeout    time.Duration
}

// Each entry fixes the execution context and any required Desktop method.
var writeScripts = map[string]writeScript{
	"send_background":        {capability: "sendMessage"},
	"send_queued":            {capability: "sendMessage"},
	"guard_send_attempt":     {capability: "sendMessage", main: true},
	"cancel_queued":          {capability: "cancelQueuedMessage"},
	"add_directories":        {capability: "addDirectories"},
	"send_steered_now":       {capability: "sendSteeredNow"},
	"promote_queued":         {capability: "promoteQueuedMessage"},
	"interrupt_session":      {capability: "interrupt", timeout: actionReplyTimeout},
	"respond_permission":     {capability: "respondToToolPermission"},
	"session_notice":         {capability: "getSession", timeout: 20 * time.Second},
	"answer_dialog":          {capability: "getSession", timeout: 10 * time.Second},
	"answer_offer":           {capability: "acceptSideSessionOffer", timeout: 10 * time.Second},
	"click_dialog_button":    {window: true, dialog: true},
	"click_dialog_close":     {window: true, dialog: true},
	"dialog_escape":          {main: true, window: true, dialog: true},
	"set_session_model":      {capability: "setModel"},
	"set_session_effort":     {capability: "setEffort"},
	"set_ultracode":          {capability: "applyFlagSettings"},
	"set_fast_mode":          {capability: "setFastMode"},
	"set_permission_mode":    {capability: "setPermissionMode"},
	"arm_resume":             {capability: "setLimitAutoResumeArmed"},
	"stop_background_task":   {capability: "stopTask"},
	"set_schedule_status":    {capability: "updateScheduledTaskStatus"},
	"reconnect_connector":    {capability: "mcpReconnect"},
	"enable_connector":       {capability: "mcpEnableServer"},
	"stop_session":           {capability: "stop", timeout: actionReplyTimeout},
	"rewind_session":         {capability: "rewindV2"},
	"undo_rewind":            {capability: "undoRewind"},
	"start_chip":             {capability: "start", timeout: 30 * time.Second},
	"create_scratch":         {},
	"start_session":          {capability: "start", timeout: 30 * time.Second},
	"title_started_chip":     {capability: "updateSession"},
	"set_session_title":      {capability: "updateSession"},
	"pop_started_chip":       {capability: "popBackgroundTaskSuggestionById"},
	"notify_started_chip":    {capability: "notifySpawnedTaskStarted"},
	"fork_session":           {capability: "forkSession"},
	"start_btw_child":        {capability: "startBtwChild", timeout: 30 * time.Second},
	"choose_archive":         {window: true, timeout: actionReplyTimeout},
	"confirm_archive":        {window: true, timeout: actionReplyTimeout},
	"choose_rename":          {window: true, timeout: actionReplyTimeout},
	"commit_rename":          {window: true, timeout: actionReplyTimeout},
	"cancel_rename":          {window: true, timeout: actionReplyTimeout},
	"toggle_sidebar_group":   {window: true},
	"load_sidebar_rows":      {window: true},
	"scroll_sidebar_row":     {window: true},
	"hover_sidebar_row":      {window: true},
	"open_row_menu":          {window: true},
	"close_menu":             {window: true},
	"open_activity_filter":   {window: true},
	"open_activity_options":  {window: true},
	"choose_activity_filter": {window: true},
}

type Writer struct {
	reader *Reader
}

func NewWriter(reader *Reader) *Writer { return &Writer{reader: reader} }

// Write submits a registered action once on a checked debugger connection.
// A window action must use the context issued by UI.Run.
func (w *Writer) Write(ctx context.Context, script string, out any, args ...any) error {
	spec, ok := writeScripts[script]
	if !ok {
		return fmt.Errorf("unregistered desktop write script %q", script)
	}
	return w.write(ctx, spec, script, out, args...)
}

func (w *Writer) write(ctx context.Context, spec writeScript, script string, out any, args ...any) error {
	if spec.window {
		if w.reader.host != nil {
			return ErrWindowRequired
		}
		job := WindowFromContext(ctx)
		if job == nil || job.ui.writer != w {
			return ErrWindowRequired
		}
		return job.write(ctx, spec, script, out, args...)
	}
	if w.reader.host != nil {
		return w.reader.hostScript(ctx, spec.capability, script, out, args...)
	}
	checked, err := w.reader.checked(ctx)
	if err != nil {
		return err
	}
	evaluate := checked.target.Evaluate
	if spec.timeout > 0 {
		evaluate = func(ctx context.Context, expr string) (json.RawMessage, error) {
			return checked.target.EvaluateWithTimeout(ctx, expr, spec.timeout)
		}
	}
	return evalScript(ctx, checked, evaluate, spec, nil, script, out, args...)
}

func evalScript(ctx context.Context, checked *checkedTarget, evaluate func(context.Context, string) (json.RawMessage, error), spec writeScript, guard *windowPage, script string, out any, args ...any) error {
	if spec.capability != "" && !checked.health.Capabilities[spec.capability] {
		return &InterfaceUnavailable{Name: spec.capability}
	}
	if spec.dialog && spec.main {
		if len(args) != 2 {
			return fmt.Errorf("%s requires a dialog key and identity", script)
		}
		// The trusted gesture runs in Electron. Recheck the pinned page,
		// dialog and turn inside that evaluation, immediately before the gesture.
		proof, err := pagejs.Render("read_dialog", args[0], "escape", args[1], guard)
		if err != nil {
			return err
		}
		if _, err := cdp.InPage(checked.id, proof); err != nil {
			return err
		}
		args = []any{proof}
	}
	if spec.main && spec.window {
		// Main-process window scripts receive the pinned webContents ID.
		args = append([]any{checked.id}, args...)
	}
	expr, err := pagejs.Render(script, args...)
	if err != nil {
		return err
	}
	if !spec.main {
		if spec.dialog {
			// The read and gesture use the same selection logic in one renderer evaluation.
			expr, err = withDialogReader(expr)
			if err != nil {
				return err
			}
		}
		if guard != nil {
			match, err := pagejs.Render("window_matches", guard)
			if err != nil {
				return err
			}
			expr = "(async()=>(" + match + "?{matched:true,value:await " + expr + "}:{matched:false}))()"
		}
		expr, err = cdp.InPage(checked.id, expr)
		if err != nil {
			return err
		}
	}
	if spec.timeout > 0 {
		eval, cancel := context.WithTimeout(ctx, spec.timeout)
		defer cancel()
		ctx = eval
	}
	result, err := evaluate(ctx, expr)
	if err != nil {
		return err
	}
	if guard != nil && !spec.main {
		var reply struct {
			Matched bool
			Value   json.RawMessage
		}
		if err := json.Unmarshal(result, &reply); err != nil {
			return fmt.Errorf("decode window write %q: %w", script, err)
		}
		if !reply.Matched {
			return ErrWindowChanged
		}
		result = reply.Value
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(result, out); err != nil {
		return fmt.Errorf("decode desktop script %q: %w", script, err)
	}
	return nil
}

func readWindowScript(ctx context.Context, checked *checkedTarget, script string, out any, args ...any) error {
	err := evalScript(ctx, checked, checked.target.EvaluateRead, writeScript{}, nil, script, out, args...)
	if errors.Is(err, cdp.ErrNoReply) {
		return fmt.Errorf("%w: %w", cdp.ErrUnavailable, err)
	}
	return err
}
