package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/pagejs"
)

const DialogDismiss = "Dismiss"

var (
	ErrDialogChanged   = errors.New("DIALOG_CHANGED")
	ErrDialogInterrupt = errors.New("WOULD_INTERRUPT")
	ErrDialogShowing   = errors.New("STILL_SHOWING")
	errDialogClick     = errors.New("CLICK_FAILED")
)

type dialogState struct {
	Status   string
	Identity string
	Buttons  []string
}

// PressDialog performs a tap on the pinned Desktop window. Reserve, when
// supplied, runs before any possible gesture to protect an uncertain prior tap.
func (u *UI) PressDialog(ctx context.Context, key, hash, label string, index int, reserve func() error) (bool, error) {
	var closed bool
	err := u.Run(ctx, func(job context.Context) error {
		window := WindowFromContext(job)
		var state dialogState
		if err := window.Read(job, "read_dialog", &state, key, "", "", window.page); err != nil {
			return err
		}
		switch state.Status {
		case "gone":
			closed = true
			return nil
		case "present":
			if DialogHash(state.Identity) != hash {
				return ErrDialogChanged
			}
		default:
			return ErrDialogChanged
		}

		dismiss := label == DialogDismiss && index == -1
		if !dismiss && (index < 0 || index >= len(state.Buttons) || state.Buttons[index] != label) {
			return ErrDialogChanged
		}
		if reserve != nil {
			if err := reserve(); err != nil {
				return err
			}
		}
		if !dismiss {
			var err error
			closed, err = dialogGesture(job, window, key, "click_dialog_button", 20, state.Identity, label, index)
			return err
		}

		var err error
		closed, err = dialogGesture(job, window, key, "click_dialog_close", 10, state.Identity)
		if closed || err != nil && !errors.Is(err, ErrDialogShowing) {
			return err
		}
		closed, err = dialogGesture(job, window, key, "dialog_escape", 10, state.Identity)
		return err
	})
	return closed, err
}

func dialogGesture(ctx context.Context, window *Window, key, script string, reads int, args ...any) (bool, error) {
	var result string
	writer := window.ui.writer
	err := writer.Write(ctx, script, &result, append([]any{key}, args...)...)
	if errors.Is(err, cdp.ErrNoReply) || result == "uncertain" {
		// Verify against the original page. An unavailable or changed page
		// leaves the outcome unknown and can never lead to another gesture.
		verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), 4*time.Second)
		defer cancel()
		var state dialogState
		if readErr := writer.reader.Read(verify, "", "read_dialog", &state, key, "", "", window.page); readErr == nil && state.Status == "gone" {
			return true, nil
		}
		return false, cdp.ErrNoReply
	}
	if err != nil {
		return false, err
	}
	switch result {
	case "gone":
		return true, nil
	case "none":
		return false, nil
	case "changed":
		return false, ErrDialogChanged
	case "unsafe":
		return false, ErrDialogInterrupt
	case "disabled":
		return false, errDialogClick
	case "clicked":
		return verifyDialogClosed(ctx, window, key, reads)
	default:
		return false, errDialogClick
	}
}

func verifyDialogClosed(ctx context.Context, window *Window, key string, reads int) (bool, error) {
	for range reads {
		select {
		case <-ctx.Done():
			return false, cdp.ErrNoReply
		case <-time.After(300 * time.Millisecond):
		}
		var after dialogState
		if err := window.Read(ctx, "read_dialog", &after, key, "", "", window.page); err != nil {
			return false, cdp.ErrNoReply
		}
		switch after.Status {
		case "gone":
			return true, nil
		case "changed":
			return false, ErrDialogChanged
		}
	}
	return false, ErrDialogShowing
}

func withDialogReader(expr string) (string, error) {
	read, err := pagejs.Render("read_dialog")
	if err != nil {
		return "", err
	}
	return "(function(readDialog){return " + expr + "})(" + strings.TrimSuffix(read, "()") + ")", nil
}

func DialogHash(identity string) string {
	digest := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(digest[:])
}

func (r *Reader) DialogGone(ctx context.Context, key, hash string) (bool, error) {
	if r.host != nil {
		return true, nil
	}
	var state dialogState
	err := r.Read(ctx, "", "read_dialog", &state, key)
	return state.Status == "gone" || state.Status == "present" && DialogHash(state.Identity) != hash, err
}

// ValidDialogKey applies the same length unit as the browser snapshot slice.
func ValidDialogKey(key string) bool {
	units := 0
	for _, char := range key {
		units++
		if char > 0xffff {
			units++
		}
	}
	return units > 0 && units <= 80
}
