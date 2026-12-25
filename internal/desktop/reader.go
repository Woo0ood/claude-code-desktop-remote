// Package desktop reads data from Claude Desktop.
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"sync/atomic"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/pagejs"
)

const (
	connectionBudget = 4 * time.Second
	retryInterval    = 4 * time.Second
)

// knownVersions are the Claude Desktop versions the page scripts were checked against. Another version
// only logs a warning: Claude updates often, and a missing interface is reported by its own feature.
// 3.1623.0 is the version upstream recorded; 18.35363.2 was checked read-only on 2026-12-05;
// 19.56994.1 was checked read-only on Windows on 2026-12-24.
var knownVersions = map[string]bool{"3.1623.0": true, "18.35363.2": true, "19.56994.1": true}

// KnownVersion reports whether the page scripts were checked against this Claude Desktop version.
func KnownVersion(version string) bool { return knownVersions[version] }

// Health describes the selected renderer. The capability map lists method
// names and two combined checks, contextUsage and planUsage.
type Health struct {
	Version      string
	Capabilities map[string]bool
}

// InterfaceUnavailable identifies a missing Claude Desktop interface.
type InterfaceUnavailable struct {
	Name string
}

func (e *InterfaceUnavailable) Error() string {
	switch e.Name {
	case "contextUsage":
		return "Claude Desktop lacks getContextUsageSummary and getContextUsage"
	case "planUsage":
		return "Claude Desktop plan usage requires the chat origin, fetch, document.cookie and AbortSignal.timeout"
	default:
		return "Claude Desktop interface unavailable: " + e.Name
	}
}

// Only explicitly reviewed renderer scripts may run through Read.
var readScripts = map[string]struct{}{
	"can_rewind":              {},
	"count_rows":              {},
	"list_session_directory":  {},
	"read_extras":             {},
	"read_detected_projects":  {},
	"read_start_chip":         {},
	"read_dialog":             {},
	"read_halt_state":         {},
	"read_pending":            {},
	"read_start_defaults":     {},
	"read_tier":               {},
	"read_fast_all":           {},
	"read_commands":           {},
	"read_context_usage":      {},
	"read_plan_usage":         {},
	"read_resume_state":       {},
	"read_rewind_session":     {},
	"read_running_all":        {},
	"read_send_state":         {},
	"scrape_sidebar":          {},
	"search_sessions":         {},
	"read_repository_session": {},
	"read_background_tasks":   {},
	"read_task_output":        {},
	"read_schedule":           {},
	"read_connectors":         {},
	"read_suggestion":         {},
}

// Reader shares a checked debugger connection across read-only calls.
type Reader struct {
	host   Host
	port   atomic.Int32
	logger *log.Logger
	life   context.Context
	stop   context.CancelFunc

	gate    chan struct{} // Serializes connection setup and changes to current.
	conn    *cdp.Conn
	current *checkedTarget
	manager *managerLookup
	link    linkStatus
}

type checkedTarget struct {
	target  *cdp.Target
	id      int
	health  Health
	manager *managerLookup
}

func NewReader(port int, logger *log.Logger) *Reader {
	if logger == nil {
		logger = log.Default()
	}
	life, stop := context.WithCancel(context.Background())
	r := &Reader{logger: logger, life: life, stop: stop, gate: make(chan struct{}, 1)}
	r.port.Store(int32(port))
	return r
}

// CheckPort uses the normal debugger check without leaving a connection open.
func CheckPort(ctx context.Context, port int) (Health, error) {
	reader := NewReader(port, log.New(io.Discard, "", 0))
	defer reader.close()
	return reader.Check(ctx)
}

// Port returns the debugger port the reader dials.
func (r *Reader) Port() int { return int(r.port.Load()) }

// SetPort switches to another debugger port. The current connection is closed,
// so Run and the next read dial the new port.
func (r *Reader) SetPort(port int) {
	r.gate <- struct{}{}
	r.port.Store(int32(port))
	if r.conn != nil {
		r.conn.Close()
		r.conn = nil
	}
	r.current = nil
	r.manager = nil
	<-r.gate

	// Taken after the gate: Status holds link.mu while it waits for the gate.
	r.link.mu.Lock()
	r.link.checkedAt = time.Time{}
	r.link.downSince = time.Time{}
	r.link.mu.Unlock()
	r.link.everUp.Store(false)
}

// Run checks the debugger at startup and reconnects after loss. Canceling ctx
// closes the connection and stops this reader permanently.
func (r *Reader) Run(ctx context.Context) {
	defer r.close()
	if r.host != nil {
		<-ctx.Done()
		return
	}
	for ctx.Err() == nil {
		checked, err := r.checked(ctx)
		if err == nil {
			select {
			case <-checked.target.Done():
				continue
			case <-ctx.Done():
				return
			}
		}

		timer := time.NewTimer(retryInterval)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

// Check returns the health of the current window, connecting if needed.
func (r *Reader) Check(ctx context.Context) (Health, error) {
	if r.host != nil {
		return r.host.Health(ctx)
	}
	checked, err := r.checked(ctx)
	if err != nil {
		return Health{}, err
	}
	return Health{Version: checked.health.Version, Capabilities: maps.Clone(checked.health.Capabilities)}, nil
}

// Read runs a registered renderer script when its requested capability is
// present. An empty capability can be used for a script that needs no interface.
func (r *Reader) Read(ctx context.Context, capability, script string, out any, args ...any) error {
	if _, ok := readScripts[script]; !ok {
		return fmt.Errorf("unregistered read-only desktop script %q", script)
	}
	if r.host != nil {
		return r.hostScript(ctx, capability, script, out, args...)
	}
	body, err := pagejs.Render(script, args...)
	if err != nil {
		return err
	}
	if script == "scrape_sidebar" {
		body, err = withDialogReader(body)
		if err != nil {
			return err
		}
	}
	checked, err := r.checked(ctx)
	if err != nil {
		return err
	}
	if capability != "" && !checked.health.Capabilities[capability] {
		return &InterfaceUnavailable{Name: capability}
	}
	expr, err := cdp.InPage(checked.id, body)
	if err != nil {
		return err
	}
	result, err := checked.target.EvaluateRead(ctx, expr)
	if errors.Is(err, cdp.ErrNoReply) {
		return fmt.Errorf("%w: %w", cdp.ErrUnavailable, err)
	}
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(result, out); err != nil {
		return fmt.Errorf("decode desktop script %q: %w", script, err)
	}
	return nil
}

// ReadJSON runs a renderer script whose result is a JSON string.
func (r *Reader) ReadJSON(ctx context.Context, capability, script string, out any, args ...any) error {
	var result string
	if err := r.Read(ctx, capability, script, &result, args...); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(result), out); err != nil {
		return fmt.Errorf("decode JSON from desktop script %q: %w", script, err)
	}
	return nil
}

func (r *Reader) checked(ctx context.Context) (*checkedTarget, error) {
	return r.checkedTarget(ctx, true)
}

func (r *Reader) checkedTarget(ctx context.Context, renderer bool) (*checkedTarget, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.life, cancel)
	defer stop()

	connectCtx, finishConnect := context.WithTimeout(ctx, connectionBudget)
	defer finishConnect()
	select {
	case r.gate <- struct{}{}:
		defer func() { <-r.gate }()
	case <-connectCtx.Done():
		return nil, fmt.Errorf("%w: wait for desktop connection: %w", cdp.ErrUnavailable, connectCtx.Err())
	}
	if r.life.Err() != nil {
		return nil, fmt.Errorf("%w: desktop reader stopped", cdp.ErrUnavailable)
	}
	if err := connectCtx.Err(); err != nil {
		return nil, fmt.Errorf("%w: connect to desktop: %w", cdp.ErrUnavailable, err)
	}
	if checked := r.current; checked != nil {
		select {
		case <-checked.target.Done():
			r.current = nil
		default:
			return checked, nil
		}
	}

	if r.conn == nil {
		conn, err := cdp.Dial(connectCtx, r.Port())
		if err != nil {
			return nil, err
		}
		r.conn = conn
	}
	target, err := r.conn.Target(connectCtx)
	finishConnect()
	if err != nil {
		return nil, err
	}
	if r.manager == nil || r.manager.connectionDone != target.ConnectionDone() {
		r.manager = &managerLookup{connectionDone: target.ConnectionDone(), gate: make(chan struct{}, 1)}
	}
	if !renderer {
		return &checkedTarget{target: target, manager: r.manager}, nil
	}
	id, _, err := target.Probe(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: select desktop window: %w", cdp.ErrUnavailable, err)
	}
	health, err := inspect(ctx, target, id)
	if err != nil {
		return nil, fmt.Errorf("%w: check desktop: %w", cdp.ErrUnavailable, err)
	}
	select {
	case <-target.Done():
		return nil, fmt.Errorf("%w: debugger closed during self-check", cdp.ErrUnavailable)
	default:
	}
	if !knownVersions[health.Version] {
		if health.Version == "" {
			r.logger.Print("warning: Claude Desktop version unavailable")
		} else {
			r.logger.Printf("warning: unknown Claude Desktop version %q", health.Version)
		}
	}
	r.current = &checkedTarget{target: target, id: id, health: health, manager: r.manager}
	r.link.everUp.Store(true)
	return r.current, nil
}

func inspect(ctx context.Context, target *cdp.Target, id int) (Health, error) {
	var health Health
	versionJS, err := pagejs.Render("desktop_version")
	if err != nil {
		return health, err
	}
	version, err := target.EvaluateRead(ctx, versionJS)
	if errors.Is(err, cdp.ErrUnavailable) || errors.Is(err, cdp.ErrNoReply) {
		return health, err
	}
	if err == nil {
		_ = json.Unmarshal(version, &health.Version)
	}

	capabilitiesJS, err := pagejs.Render("read_capabilities")
	if err != nil {
		return health, err
	}
	expr, err := cdp.InPage(id, capabilitiesJS)
	if err != nil {
		return health, err
	}
	result, err := target.EvaluateRead(ctx, expr)
	if err != nil {
		return health, err
	}
	if err := json.Unmarshal(result, &health.Capabilities); err != nil {
		return health, fmt.Errorf("decode desktop capabilities: %w", err)
	}
	if health.Capabilities == nil {
		return health, errors.New("desktop capability check returned null")
	}
	return health, nil
}

func (r *Reader) close() {
	r.stop()
	r.gate <- struct{}{}
	defer func() { <-r.gate }()
	if r.conn != nil {
		r.conn.Close()
		r.conn = nil
		r.current = nil
		r.manager = nil
	}
}
