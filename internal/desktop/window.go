package desktop

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
)

type windowPage struct {
	Href     string  `json:"href"`
	Document float64 `json:"document"`
	Entry    string  `json:"entry"`
}

// Window tracks one job's renderer and temporary sidebar changes. Consumers
// use it synchronously during UI.Run, including for read-only verification.
type Window struct {
	ui       *UI
	checked  *checkedTarget
	page     windowPage
	input    time.Time
	deadline time.Time

	mu            sync.Mutex
	submitted     bool
	retried       bool
	verifiedWrite bool
	stopped       error
	undo          []func(context.Context) error
}

func (u *UI) pinWindow(ctx context.Context, input, deadline time.Time) (*Window, error) {
	checked, err := u.writer.reader.checked(ctx)
	if err != nil {
		return nil, err
	}
	w := &Window{ui: u, checked: checked, input: input, deadline: deadline}
	if err := w.read(ctx, "read_window", &w.page); err != nil {
		return nil, err
	}
	if w.page.Href == "" || w.page.Document == 0 {
		return nil, ErrWindowChanged
	}
	return w, nil
}

func (w *Window) write(ctx context.Context, spec writeScript, script string, out any, args ...any) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if w.stopped != nil {
		return w.stopped
	}
	input, idle := w.ui.sampleIdle()
	if !idle || input.After(w.input.Add(inputTolerance)) {
		if w.submitted || w.retried {
			w.stopped = ErrUserActive
			return w.stopped
		}
		// Only the idle check ran. Wait once more for this same action,
		// retaining its page guard and the original idle waiting budget.
		w.retried = true
		input, err := w.ui.waitIdle(ctx, w.deadline)
		if err != nil {
			w.stopped = err
			return err
		}
		w.input = input
	}
	if spec.main {
		var current windowPage
		if err := w.read(ctx, "read_window", &current); err != nil {
			w.stopped = err
			return err
		}
		if current != w.page {
			w.stopped = ErrWindowChanged
			return w.stopped
		}
		if input, idle := w.ui.sampleIdle(); !idle || input.After(w.input.Add(inputTolerance)) {
			w.stopped = ErrUserActive
			return w.stopped
		}
	}

	w.submitted = true
	err := evalScript(ctx, w.checked, w.checked.target.Evaluate, spec, &w.page, script, out, args...)
	if err != nil {
		w.stopped = err
	}
	return err
}

func (w *Window) finish(ctx context.Context, err error) error {
	w.mu.Lock()
	stopped := w.stopped
	w.mu.Unlock()
	if stopped != nil {
		// A callback can settle a lost receipt with read-only evidence.
		if errors.Is(stopped, cdp.ErrNoReply) && err == nil && (len(w.undo) == 0 || w.verifiedWrite) {
			return nil
		}
		return joinWindowError(err, stopped)
	}
	if errors.Is(err, cdp.ErrNoReply) || errors.Is(err, ErrWindowChanged) {
		return err
	}
	for i := len(w.undo) - 1; i >= 0; i-- {
		if restoreErr := w.undo[i](ctx); restoreErr != nil {
			return joinWindowError(err, restoreErr)
		}
	}
	return err
}

func joinWindowError(action, other error) error {
	if action == nil {
		return other
	}
	if errors.Is(action, other) {
		return action
	}
	return errors.Join(other, action)
}

// Read uses the job's target for a registered read-only renderer script.
func (w *Window) Read(ctx context.Context, script string, out any, args ...any) error {
	if _, ok := readScripts[script]; !ok {
		return fmt.Errorf("unregistered read-only desktop script %q", script)
	}
	return w.read(ctx, script, out, args...)
}

func (w *Window) read(ctx context.Context, script string, out any, args ...any) error {
	return readWindowScript(ctx, w.checked, script, out, args...)
}

func (w *Window) action(ctx context.Context, script string, args ...any) (bool, error) {
	var applied bool
	err := w.ui.writer.Write(ctx, script, &applied, args...)
	return applied, err
}

type sidebarControls struct {
	RowFound     bool
	Rows         int
	Groups       map[string]bool
	RowMenu      string
	FilterMenu   string
	ActivityMenu string
	LastActivity string
	Menus        []string
}

func (w *Window) sidebar(ctx context.Context, id string) (sidebarControls, error) {
	var controls sidebarControls
	err := w.read(ctx, "read_sidebar_controls", &controls, id)
	return controls, err
}

func (w *Window) waitSidebar(ctx context.Context, id string, timeout time.Duration, ready func(sidebarControls) bool) (sidebarControls, error) {
	deadline := time.Now().Add(timeout)
	for {
		controls, err := w.sidebar(ctx, id)
		if err != nil || ready(controls) || !time.Now().Before(deadline) {
			return controls, err
		}
		timer := time.NewTimer(min(25*time.Millisecond, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return controls, ctx.Err()
		case <-timer.C:
		}
	}
}

// RevealRow expands collapsed groups and loads the sidebar until id appears.
// When available, preferred is the target group's show-more row key.
func (w *Window) RevealRow(ctx context.Context, id, preferred string) (bool, error) {
	state, err := w.sidebar(ctx, id)
	if err != nil || state.RowFound {
		return state.RowFound, err
	}
	keys := slices.Sorted(maps.Keys(state.Groups))
	for _, key := range keys {
		if state.Groups[key] {
			continue
		}
		applied, err := w.action(ctx, "toggle_sidebar_group", key, false)
		if err != nil {
			return false, err
		}
		if !applied {
			continue
		}
		w.undo = append(w.undo, func(ctx context.Context) error {
			return w.restoreGroup(ctx, key)
		})
		state, err = w.waitSidebar(ctx, id, 900*time.Millisecond, func(s sidebarControls) bool {
			return s.Groups[key]
		})
		if err != nil || state.RowFound {
			return state.RowFound, err
		}
		if !state.Groups[key] {
			return false, errors.New("GROUP_NOT_EXPANDED")
		}
	}

	for range 30 {
		applied, err := w.action(ctx, "load_sidebar_rows", preferred)
		if err != nil || !applied {
			return false, err
		}
		before := state.Rows
		state, err = w.waitSidebar(ctx, id, 1500*time.Millisecond, func(s sidebarControls) bool {
			return s.RowFound || s.Rows > before
		})
		if err != nil || state.RowFound {
			return state.RowFound, err
		}
		if state.Rows <= before {
			break
		}
	}
	return false, nil
}

func (w *Window) restoreGroup(ctx context.Context, key string) error {
	state, err := w.sidebar(ctx, "")
	if err != nil {
		return err
	}
	if expanded, exists := state.Groups[key]; exists && !expanded {
		return nil
	}
	applied, err := w.action(ctx, "toggle_sidebar_group", key, true)
	if err != nil {
		return err
	}
	if applied {
		state, err = w.waitSidebar(ctx, "", 900*time.Millisecond, func(s sidebarControls) bool {
			expanded, exists := s.Groups[key]
			return exists && !expanded
		})
		if err != nil {
			return err
		}
		if expanded, exists := state.Groups[key]; exists && !expanded {
			return nil
		}
	}
	return errors.New("GROUP_NOT_RESTORED")
}

// OpenRowMenu opens the specified sidebar row's menu. UI.Run closes the
// menu on return if it is still open and the job still owns the window.
func (w *Window) OpenRowMenu(ctx context.Context, id string) (string, error) {
	for _, script := range []string{"scroll_sidebar_row", "hover_sidebar_row", "open_row_menu"} {
		applied, err := w.action(ctx, script, id)
		if err != nil {
			return "", err
		}
		if !applied {
			return "", errors.New("MENU_FAILED")
		}
	}
	state, err := w.waitSidebar(ctx, id, 260*time.Millisecond, func(s sidebarControls) bool {
		return ownsMenu(s, s.RowMenu, "")
	})
	if err != nil {
		return "", err
	}
	if !ownsMenu(state, state.RowMenu, "") {
		return "", errors.New("NO_LIVE_MENU")
	}
	menuID := state.RowMenu
	w.undo = append(w.undo, func(ctx context.Context) error {
		return w.closeMenu(ctx, menuID, "")
	})
	return menuID, nil
}

// AllowAllActivity relaxes Last activity and registers a verified restore.
func (w *Window) AllowAllActivity(ctx context.Context) error {
	var before string
	err := w.withActivityMenu(ctx, func(s sidebarControls) error {
		before = s.LastActivity
		if strings.EqualFold(before, "all") {
			return nil
		}
		applied, err := w.action(ctx, "choose_activity_filter", s.FilterMenu, s.ActivityMenu, before, "All")
		if err != nil {
			return err
		}
		if !applied {
			return errors.New("FILTER_RELAX_FAILED")
		}
		w.undo = append(w.undo, func(ctx context.Context) error {
			err := w.withActivityMenu(ctx, func(s sidebarControls) error {
				if s.LastActivity == before {
					return nil
				}
				if !strings.EqualFold(s.LastActivity, "all") {
					return ErrWindowChanged
				}
				applied, err := w.action(ctx, "choose_activity_filter", s.FilterMenu, s.ActivityMenu, s.LastActivity, before)
				if err == nil && !applied {
					err = errors.New("FILTER_NOT_RESTORED")
				}
				return err
			})
			if err != nil {
				return err
			}
			return w.verifyActivity(ctx, before)
		})
		return nil
	})
	if err != nil || strings.EqualFold(before, "all") {
		return err
	}
	return w.verifyActivity(ctx, "All")
}

func (w *Window) verifyActivity(ctx context.Context, want string) error {
	return w.withActivityMenu(ctx, func(s sidebarControls) error {
		if !strings.EqualFold(s.LastActivity, want) {
			return errors.New("FILTER_NOT_APPLIED")
		}
		return nil
	})
}

func (w *Window) withActivityMenu(ctx context.Context, use func(sidebarControls) error) (err error) {
	applied, err := w.action(ctx, "open_activity_filter")
	if err != nil {
		return err
	}
	if !applied {
		return errors.New("NO_FILTER_BUTTON")
	}
	state, err := w.waitSidebar(ctx, "", 600*time.Millisecond, func(s sidebarControls) bool {
		return ownsMenu(s, s.FilterMenu, "")
	})
	if err != nil {
		return err
	}
	if !ownsMenu(state, state.FilterMenu, "") {
		return errors.New("NO_FILTER_MENU")
	}
	root := state.FilterMenu
	defer func() {
		if w.stopped == nil {
			if closeErr := w.closeMenu(ctx, root, state.ActivityMenu); closeErr != nil {
				err = joinWindowError(err, closeErr)
			}
		}
	}()

	for _, click := range []bool{false, true} {
		applied, err = w.action(ctx, "open_activity_options", root, click)
		if err != nil {
			return err
		}
		if !applied {
			break
		}
		wait := 400 * time.Millisecond
		if click {
			wait = 2 * time.Second
		}
		state, err = w.waitSidebar(ctx, "", wait, func(s sidebarControls) bool {
			return s.LastActivity != "" && ownsMenu(s, root, s.ActivityMenu)
		})
		if err != nil {
			return err
		}
		if state.LastActivity != "" && ownsMenu(state, root, state.ActivityMenu) {
			return use(state)
		}
		if !ownsMenu(state, root, "") {
			break
		}
	}
	return errors.New("NO_FILTER_SUBMENU")
}

func ownsMenu(state sidebarControls, root, submenu string) bool {
	count := 1
	if submenu != "" {
		count++
	}
	return root != "" && len(state.Menus) == count && slices.Contains(state.Menus, root) &&
		(submenu == "" || submenu != root && slices.Contains(state.Menus, submenu))
}

func (w *Window) closeMenu(ctx context.Context, root, submenu string) error {
	state, err := w.sidebar(ctx, "")
	if err != nil || len(state.Menus) == 0 {
		return err
	}
	if !slices.Contains(state.Menus, submenu) {
		submenu = ""
	}
	if !ownsMenu(state, root, submenu) {
		return ErrWindowChanged
	}
	applied, err := w.action(ctx, "close_menu", root, submenu)
	if err != nil {
		return err
	}
	if applied {
		state, err = w.waitSidebar(ctx, "", 600*time.Millisecond, func(s sidebarControls) bool { return len(s.Menus) == 0 })
		if err != nil || len(state.Menus) == 0 {
			return err
		}
	}
	return errors.New("MENU_NOT_CLOSED")
}
