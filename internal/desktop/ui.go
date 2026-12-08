package desktop

import (
	"context"
	"errors"
	"math"
	"time"

	"ccdr/internal/platform"
)

var (
	ErrUserActive = errors.New("USER_ACTIVE")
	// ErrIdleTimeout means the idle wait expired before any window write.
	ErrIdleTimeout    = idleTimeout{}
	ErrWindowChanged  = errors.New("WINDOW_CHANGED")
	ErrWindowRequired = errors.New("WINDOW_OWNERSHIP_REQUIRED")
)

type idleTimeout struct{}

func (idleTimeout) Error() string { return ErrUserActive.Error() }
func (idleTimeout) Unwrap() error { return ErrUserActive }

const (
	idlePollInterval = 500 * time.Millisecond
	idleMaxWait      = 240 * time.Second
	inputTolerance   = 1500 * time.Millisecond
)

var windowGate = make(chan struct{}, 1)

type UI struct {
	writer *Writer
	probe  func() (time.Duration, error)
	gate   func() int // idle seconds required before a window write, read on every check
}

// NewUI reads idleGateSeconds on every check, so a changed setting applies at once.
func NewUI(writer *Writer, system platform.Platform, idleGateSeconds func() int) *UI {
	return newUI(writer, system.IdleFor, idleGateSeconds)
}

func newUI(writer *Writer, probe func() (time.Duration, error), idleGateSeconds func() int) *UI {
	return &UI{writer: writer, probe: probe, gate: idleGateSeconds}
}

func (u *UI) minIdle() time.Duration {
	seconds := min(max(0, int64(u.gate())), math.MaxInt64/int64(time.Second))
	return time.Duration(seconds) * time.Second
}

func (u *UI) Idle() bool {
	if u.writer != nil && u.writer.reader.host != nil {
		return true
	}
	_, idle := u.sampleIdle()
	return idle
}

func (u *UI) sampleIdle() (time.Time, bool) {
	need := u.minIdle()
	if need == 0 {
		return time.Time{}, true
	}
	since, err := u.probe()
	return time.Now().Add(-since), err == nil && since >= need
}

func (u *UI) waitIdle(ctx context.Context, deadline time.Time) (time.Time, error) {
	for {
		if err := ctx.Err(); err != nil {
			return time.Time{}, err
		}
		if !time.Now().Before(deadline) {
			return time.Time{}, ErrIdleTimeout
		}
		if input, idle := u.sampleIdle(); idle && time.Now().Before(deadline) {
			return input, ctx.Err()
		}
		timer := time.NewTimer(min(idlePollInterval, time.Until(deadline)))
		select {
		case <-ctx.Done():
			timer.Stop()
			return time.Time{}, ctx.Err()
		case <-timer.C:
		}
	}
}

type windowContextKey struct{}

// WindowFromContext returns the window pinned by UI.Run.
func WindowFromContext(ctx context.Context) *Window {
	window, _ := ctx.Value(windowContextKey{}).(*Window)
	return window
}

// Run serializes window jobs across the process. Bridge calls use Writer
// directly and can proceed while a window job waits for idle.
func (u *UI) Run(ctx context.Context, run func(context.Context) error) error {
	if u.writer != nil && u.writer.reader.host != nil {
		return &InterfaceUnavailable{Name: "window"}
	}
	deadline := time.Now().Add(idleMaxWait)
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case windowGate <- struct{}{}:
		defer func() { <-windowGate }()
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return ErrIdleTimeout
	}
	input, err := u.waitIdle(ctx, deadline)
	if err != nil {
		return err
	}
	window, err := u.pinWindow(ctx, input, deadline)
	if err != nil {
		return err
	}
	job, cancel := context.WithCancel(context.WithValue(ctx, windowContextKey{}, window))
	defer func() {
		cancel()
		// Drain a write that started before the callback returned.
		window.mu.Lock()
		window.mu.Unlock()
	}()
	return window.finish(job, run(job))
}
