package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/pagejs"
)

// ErrManagerUnknown means that an empty held list cannot establish absence.
var ErrManagerUnknown = errors.New("manager unknown")

const (
	managerMissBackoff = 10 * time.Minute
	managerObjectGroup = "ccdr-manager-lookup"
	maxListenerVisits  = 400
	maxListenerDepth   = 4
	maxObjectDepth     = 3
	maxObjectFields    = 80
)

type managerLookup struct {
	connectionDone <-chan struct{}
	gate           chan struct{}
	pinAttempted   bool // Guarded by gate, including submissions with a lost reply.
	retryLookupAt  time.Time
}

type heldRead struct {
	HeldInput
	ManagerKnown bool
}

func (m *managerLookup) held(ctx context.Context, target *cdp.Target, id string) (HeldInput, error) {
	var held heldRead
	err := m.readPinned(ctx, target, "read_held_uuids", &held, func() bool { return held.ManagerKnown }, id)
	return held.HeldInput, err
}

// These scripts read the pinned main-process manager and take no renderer target.
var managerReadScripts = map[string]struct{}{
	"read_held_uuids":    {},
	"read_model_catalog": {},
}

// ModelIDs reads the manager's availableCodeModelIds without probing a window.
func (r *Reader) ModelIDs(ctx context.Context) ([]string, error) {
	var result struct {
		ManagerKnown bool
		IDs          []string
	}
	if r.host != nil {
		err := r.hostScript(ctx, "", "read_model_catalog", &result)
		return result.IDs, err
	}
	checked, err := r.checkedTarget(ctx, false)
	if err != nil {
		return nil, err
	}
	err = checked.manager.readPinned(ctx, checked.target, "read_model_catalog", &result, func() bool { return result.ManagerKnown })
	if err == nil && result.IDs == nil {
		err = &InterfaceUnavailable{Name: "availableCodeModelIds"}
	}
	return result.IDs, err
}

func (m *managerLookup) readPinned(ctx context.Context, target *cdp.Target, script string, out any, known func() bool, args ...any) error {
	if _, ok := managerReadScripts[script]; !ok {
		return fmt.Errorf("unregistered manager read script %q", script)
	}
	ctx, cancel := context.WithTimeout(ctx, connectionBudget)
	defer cancel()
	select {
	case m.gate <- struct{}{}:
		defer func() { <-m.gate }()
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", cdp.ErrUnavailable, ctx.Err())
	}

	shape, err := pagejs.Render("manager_sessions")
	if err != nil {
		return err
	}
	shape = strings.TrimSuffix(shape, "()")
	body, err := pagejs.Render(script, args...)
	if err != nil {
		return err
	}
	expr := "(function(managerSessions){return " + body + "})(" + shape + ")"
	read := func() error {
		value, err := target.EvaluateRead(ctx, expr)
		if errors.Is(err, cdp.ErrNoReply) {
			return fmt.Errorf("%w: %w", cdp.ErrUnavailable, err)
		}
		if err != nil {
			return err
		}
		return json.Unmarshal(value, out)
	}
	if err := read(); err != nil || known() {
		return err
	}
	if m.pinAttempted || time.Now().Before(m.retryLookupAt) {
		return ErrManagerUnknown
	}
	if err := m.locate(ctx, target, shape); err != nil {
		return err
	}
	if err := read(); err != nil {
		return err
	}
	if !known() {
		return ErrManagerUnknown
	}
	return nil
}

func (m *managerLookup) locate(ctx context.Context, target *cdp.Target, shape string) error {
	expr, err := pagejs.Render("manager_roots")
	if err != nil {
		return err
	}
	// Handles returned by getProperties inherit the roots' object group.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 150*time.Millisecond)
		defer cancel()
		_ = target.ReleaseObjectGroup(cleanup, managerObjectGroup)
	}()
	roots, err := target.EvaluateObject(ctx, expr, managerObjectGroup)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrManagerUnknown, err)
	}
	walk := managerWalk{
		target: target,
		test:   "function(){return !!" + shape + "(this)}",
		seen:   make(map[string]bool),
	}
	candidate, err := walk.find(ctx, roots.ObjectID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrManagerUnknown, err)
	}
	if candidate == "" {
		m.retryLookupAt = time.Now().Add(managerMissBackoff)
		return ErrManagerUnknown
	}
	pin, err := pagejs.Render("pin_manager")
	if err != nil {
		return err
	}
	pin = "function(){const managerSessions = " + shape + ";return " + strings.TrimSuffix(pin, "()") + ".call(this)}"
	result, err := target.CallFunctionOn(ctx, candidate, pin)
	m.pinAttempted = !errors.Is(err, cdp.ErrUnavailable)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrManagerUnknown, err)
	}
	if string(result) != "true" {
		return ErrManagerUnknown
	}
	return nil
}

type managerWalk struct {
	target *cdp.Target
	test   string
	seen   map[string]bool
}

type listener struct {
	id    string
	depth int
}

func (w *managerWalk) find(ctx context.Context, rootID string) (string, error) {
	roots, err := w.properties(ctx, rootID)
	if err != nil {
		return "", err
	}
	var queue []listener
	for _, root := range roots.Own {
		if root.Value.Type == "function" && root.Value.ObjectID != "" {
			queue = append(queue, listener{id: root.Value.ObjectID})
		}
	}

	for visits := 0; len(queue) > 0 && visits < maxListenerVisits; visits++ {
		fn := queue[0]
		queue = queue[1:]
		vars, err := w.scopeVariables(ctx, fn.id)
		if err != nil {
			return "", err
		}
		for _, variable := range vars {
			value := variable.Value
			if value.ObjectID == "" || value.Subtype == "proxy" || w.seen[value.ObjectID] {
				continue
			}
			switch value.Type {
			case "object":
				id, err := w.findInObject(ctx, value.ObjectID, fn.depth)
				if id != "" || err != nil {
					return id, err
				}
			case "function":
				if fn.depth < maxListenerDepth {
					w.seen[value.ObjectID] = true
					queue = append(queue, listener{id: value.ObjectID, depth: fn.depth + 1})
				}
			}
		}
	}
	return "", nil
}

func (w *managerWalk) scopeVariables(ctx context.Context, fn string) ([]cdp.Property, error) {
	props, err := w.properties(ctx, fn)
	if err != nil {
		return nil, err
	}
	var vars []cdp.Property
	for _, property := range props.Internal {
		if property.Name != "[[Scopes]]" {
			continue
		}
		scopes, err := w.properties(ctx, property.Value.ObjectID)
		if err != nil {
			return nil, err
		}
		for _, scope := range scopes.Own {
			if strings.Contains(scope.Value.Description, "Global") {
				continue
			}
			bindings, err := w.properties(ctx, scope.Value.ObjectID)
			if err != nil {
				return nil, err
			}
			vars = append(vars, bindings.Own...)
		}
	}
	return vars, nil
}

func (w *managerWalk) findInObject(ctx context.Context, id string, depth int) (string, error) {
	match, err := w.matches(ctx, id)
	if match || err != nil {
		return id, err
	}
	if depth >= maxObjectDepth {
		return "", nil
	}
	props, err := w.properties(ctx, id)
	if err != nil {
		return "", err
	}
	for _, field := range props.Own[:min(len(props.Own), maxObjectFields)] {
		value := field.Value
		if value.Type != "object" || value.Subtype == "proxy" || value.ObjectID == "" || w.seen[value.ObjectID] {
			continue
		}
		match, err := w.matches(ctx, value.ObjectID)
		if match || err != nil {
			return value.ObjectID, err
		}
	}
	return "", nil
}

func (w *managerWalk) matches(ctx context.Context, id string) (bool, error) {
	w.seen[id] = true
	value, err := w.target.CallFunctionOn(ctx, id, w.test)
	return string(value) == "true", lookupTransportError(err)
}

func (w *managerWalk) properties(ctx context.Context, id string) (cdp.Properties, error) {
	if id == "" {
		return cdp.Properties{}, nil
	}
	props, err := w.target.GetProperties(ctx, id)
	return props, lookupTransportError(err)
}

func lookupTransportError(err error) error {
	if errors.Is(err, cdp.ErrUnavailable) || errors.Is(err, cdp.ErrNoReply) {
		return err
	}
	// The inspector may no longer be able to resolve a single scope or object.
	return nil
}
