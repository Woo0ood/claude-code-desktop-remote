package desktop

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	statusCacheTTL = 4 * time.Second
	linkGrace      = 120 * time.Second
)

type DesktopState struct {
	State  string `json:"state"`
	At     string `json:"at"`
	Title  string `json:"title,omitempty"`
	Text   string `json:"text,omitempty"`
	Auto   bool   `json:"auto,omitempty"`
	Detail string `json:"detail,omitempty"`
}

type linkStatus struct {
	everUp atomic.Bool

	mu        sync.Mutex
	checkedAt time.Time
	downSince time.Time
	up        bool
}

// Status returns the phone's link indicator and banner state. A previously
// working link still displays as healthy during the brief reconnect window.
func (r *Reader) Status(ctx context.Context) (bool, DesktopState) {
	return r.status(ctx, time.Now, r.Check)
}

func (r *Reader) status(ctx context.Context, clock func() time.Time, check func(context.Context) (Health, error)) (bool, DesktopState) {
	link := &r.link
	link.mu.Lock()
	defer link.mu.Unlock()
	now := clock()
	if now.Sub(link.checkedAt) >= statusCacheTTL && ctx.Err() == nil {
		probe, cancel := context.WithTimeout(ctx, connectionBudget)
		_, err := check(probe)
		cancel()
		now = clock()
		// A request canceled by its caller says nothing about the link.
		if ctx.Err() == nil {
			link.checkedAt, link.up = now, err == nil
			if link.up {
				link.everUp.Store(true)
				link.downSince = time.Time{}
			} else if link.everUp.Load() && link.downSince.IsZero() {
				link.downSince = now
			}
		}
	}

	state := DesktopState{State: "ok", At: desktopTimestamp(now)}
	if r.host != nil && !link.up {
		state.State = "link-off"
		state.Title = "Claude Code is not available"
		state.Text = "Install claude or set cli.command."
		return false, state
	}
	if link.up || (!link.downSince.IsZero() && now.Sub(link.downSince) < linkGrace) {
		return true, state
	}
	state.State = "link-off"
	state.Title = "Claude Desktop link is off"
	state.Text = "Open Claude Desktop (Help → Troubleshooting → Enable Developer Mode if the menu is missing) and choose Developer → Enable Main Process Debugger. Claude Code Desktop Remote reconnects when the debugger is available."
	return false, state
}

func desktopTimestamp(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
