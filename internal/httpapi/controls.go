package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
)

type modelIDReader interface {
	ModelIDs(context.Context) ([]string, error)
}

type controlWriter interface {
	Write(context.Context, string, any, ...any) error
}

// ControlsAPI serves the model catalog and session controls through Claude's bridge.
type ControlsAPI struct {
	view    *ReadAPI
	jobs    *Jobs
	catalog modelIDReader
	reader  DesktopPageReader
	writer  controlWriter

	modelsMu      sync.Mutex
	modelsFlight  *catalogFlight
	commandsMu    sync.Mutex
	commandsCache map[string]*commandFlight
	tierMu        sync.Mutex
	fastMu        sync.Mutex
}

func NewControlsAPI(view *ReadAPI, jobs *Jobs, catalog modelIDReader, reader DesktopPageReader, writer controlWriter) *ControlsAPI {
	return &ControlsAPI{view: view, jobs: jobs, catalog: catalog, reader: reader, writer: writer,
		commandsCache: make(map[string]*commandFlight)}
}

// Routes returns the model catalog and session control handlers.
func (a *ControlsAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/models":        a.models,
		"POST /api/model":        a.model,
		"POST /api/effort":       a.effort,
		"GET /api/fast":          a.fastStatus,
		"POST /api/fast":         a.setFast,
		"GET /api/ext/commands":  a.commands,
		"POST /api/ext/mode":     a.mode,
		"POST /api/compact":      a.compact,
		"POST /api/ext/sidechat": a.startSideChat,
	}
}

type catalogFlight struct {
	done        chan struct{}
	models      Models
	unavailable string
}

func (a *ControlsAPI) loadModels(ctx context.Context, refresh bool) (Models, string) {
	if a.view.cfg != nil && a.view.cfg.Backend == config.BackendCLI {
		ids, err := a.catalog.ModelIDs(ctx)
		a.modelsMu.Lock()
		defer a.modelsMu.Unlock()
		cached := a.view.ModelsCache().Read()
		if err != nil {
			return cached, "Claude Code model catalog unavailable."
		}
		if len(ids) == 0 {
			return cached, ""
		}
		models := cliModelCatalog(ids, time.Now())
		if slices.Equal(cached.Models, models.Models) && maps.Equal(cached.IDs, models.IDs) {
			models = cached
		} else if err := a.view.ModelsCache().Save(models); err != nil {
			a.view.logger.Printf("save CLI models cache: %v", err)
		}
		return models, ""
	}
	a.modelsMu.Lock()
	cached := a.view.ModelsCache().Read()
	if !refresh && cached.At != nil && len(cached.Models)+len(cached.More) > 0 && time.Since(time.UnixMilli(*cached.At)) < modelCacheTTL {
		a.modelsMu.Unlock()
		return cached, ""
	}
	if flight := a.modelsFlight; flight != nil {
		a.modelsMu.Unlock()
		select {
		case <-flight.done:
			return flight.models, flight.unavailable
		case <-ctx.Done():
			return cached, "Model catalog read canceled."
		}
	}
	flight := &catalogFlight{done: make(chan struct{}), models: cached}
	a.modelsFlight = flight
	a.modelsMu.Unlock()

	readCtx, cancel := context.WithTimeout(a.view.ctx, desktopReadBudget)
	defer cancel()
	ids, err := a.catalog.ModelIDs(readCtx)
	var missing *desktop.InterfaceUnavailable
	switch {
	case errors.As(err, &missing):
		flight.unavailable = missing.Error()
	case errors.Is(err, cdp.ErrUnavailable):
		flight.unavailable = "Claude Desktop debugger unavailable."
	case err != nil:
		flight.unavailable = "Claude Desktop model manager unavailable."
	default:
		if models := modelCatalog(ids, time.Now()); len(models.Models) == 0 {
			flight.unavailable = "Claude Desktop reported no recognizable model IDs."
		} else {
			if err := a.view.ModelsCache().Save(models); err != nil {
				a.view.logger.Printf("save models cache: %v", err)
			}
			flight.models = a.view.ModelsCache().Read()
		}
	}

	a.modelsMu.Lock()
	close(flight.done)
	a.modelsFlight = nil
	a.modelsMu.Unlock()
	return flight.models, flight.unavailable
}

func (a *ControlsAPI) models(w http.ResponseWriter, r *http.Request) {
	models, unavailable := a.loadModels(r.Context(), r.URL.Query().Get("refresh") == "1")
	writeModels(w, models, unavailable, a.view.modelLabels())
}

type controlRequestBody struct {
	ID       string `json:"id"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Fast     *bool  `json:"fast"`
	Mode     string `json:"mode"`
	Confirm  string `json:"confirm"`
	OpenedBy string `json:"openedBy"`
}

func validControlID(id string) bool {
	return strings.TrimSpace(id) != "" && len(id) <= 256
}

func decodeControlBody(w http.ResponseWriter, r *http.Request) (controlRequestBody, bool) {
	var body controlRequestBody
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	if err := decoder.Decode(&body); err != nil || decoder.Decode(new(any)) != io.EOF {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return body, false
	}
	return body, true
}

func controlError(w http.ResponseWriter, err error) {
	var missing *desktop.InterfaceUnavailable
	if errors.As(err, &missing) {
		writeDiscoveryJSON(w, http.StatusServiceUnavailable, map[string]any{
			"ok": false, "error": "DESKTOP_INTERFACE_UNAVAILABLE", "message": missing.Error(),
		})
		return
	}
	switch {
	case errors.Is(err, cdp.ErrUnavailable):
		apiError(w, http.StatusServiceUnavailable, "CDP_UNAVAILABLE")
	case errors.Is(err, cdp.ErrNoReply):
		apiError(w, http.StatusGatewayTimeout, "CDP_NO_REPLY")
	default:
		apiError(w, http.StatusServiceUnavailable, "BRIDGE_ERROR")
	}
}

type sessionTier struct {
	Model          string
	Effort         string
	GetEffort      string
	Running        bool
	Ultracode      bool
	PermissionMode *string
}

func (s sessionTier) effortLabel() string {
	if s.Ultracode {
		return "ultracode"
	}
	if s.GetEffort != "" {
		return effortLabel(s.GetEffort)
	}
	return effortLabel(s.Effort)
}

func (a *ControlsAPI) readTier(ctx context.Context, id string, includeEffort bool) (*sessionTier, error) {
	var tier *sessionTier
	err := a.reader.Read(ctx, "getSession", "read_tier", &tier, id, includeEffort)
	return tier, err
}

func (a *ControlsAPI) writeControl(ctx context.Context, script string, args ...any) (string, error) {
	var reply string
	err := a.writer.Write(ctx, script, &reply, args...)
	if err == nil && reply != "OK" {
		err = errors.New("BRIDGE_ERROR")
	}
	return reply, err
}

func (a *ControlsAPI) pollTier(ctx context.Context, id string, includeEffort bool, matches func(*sessionTier) bool) (*sessionTier, error) {
	for attempt := range 12 {
		if attempt != 0 && !waitControl(ctx, 100*time.Millisecond) {
			return nil, ctx.Err()
		}
		tier, err := a.readTier(ctx, id, includeEffort)
		if err != nil {
			return nil, err
		}
		if tier != nil && matches(tier) {
			return tier, nil
		}
	}
	return nil, errTierVerify
}

func waitControl(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

var (
	modelRefusal  = regexp.MustCompile(`(?i)not (a )?recogni[sz]ed|not found`)
	errTierVerify = errors.New("VERIFY_FAILED")
)

func (a *ControlsAPI) model(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	value := strings.TrimSpace(body.Model)
	if !validControlID(body.ID) || value == "" || len(value) > 256 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	a.jobs.Start(w, r, "model", func(ctx context.Context) (map[string]any, error) {
		return a.changeModel(ctx, body.ID, value)
	})
}

func (a *ControlsAPI) changeModel(ctx context.Context, id, value string) (map[string]any, error) {
	reply := map[string]any{
		"id": id, "pending": false, "confirmed": false, "unchanged": false,
		"model": nil, "effort": nil, "applied": nil, "was": nil, "running": false, "note": "",
	}
	models, _ := a.loadModels(ctx, false)
	model := catalogModel(value, models)
	var compatibility string
	if model == "" {
		key := modelKey(value)
		switch {
		case isModelFamily(key):
			model = key
		case versionedModel.MatchString(key):
			model, _ = resolveStartModel(value, models)
			if !strings.HasPrefix(strings.ToLower(value), "claude-") {
				compatibility, _, _ = strings.Cut(key, "-")
			}
		default:
			return reply, errors.New("BAD_MODEL")
		}
	}

	a.tierMu.Lock()
	defer a.tierMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*desktopReadBudget)
	defer cancel()
	before, err := a.readTier(ctx, id, false)
	if err != nil {
		return reply, err
	}
	if before == nil {
		return reply, errors.New("NO_SUCH_SESSION")
	}
	reply["was"], reply["running"] = optionalText(before.Model), before.Running
	matches := func(tier *sessionTier) bool {
		if a.view.cfg != nil && a.view.cfg.Backend == config.BackendCLI && !isModelFamily(model) {
			return strings.EqualFold(tier.Model, model)
		}
		got, want := modelKey(tier.Model), modelKey(model)
		if isModelFamily(want) {
			family, _, _ := strings.Cut(got, "-")
			return family == want
		}
		return got == want
	}
	if matches(before) {
		reply["model"], reply["unchanged"], reply["confirmed"] = before.Model, true, true
		return reply, nil
	}

	out, err := a.writeControl(ctx, "set_session_model", id, model)
	if compatibility != "" && strings.HasPrefix(out, "THREW:") && modelRefusal.MatchString(out) {
		out, err = a.writeControl(ctx, "set_session_model", id, compatibility)
	}
	if err != nil {
		if errors.Is(err, cdp.ErrNoReply) {
			if after, readErr := a.readTier(ctx, id, false); readErr == nil && after != nil {
				reply["model"] = optionalText(after.Model)
			}
		}
		reply["note"] = strings.TrimPrefix(out, "THREW:")
		return reply, err
	}
	after, err := a.pollTier(ctx, id, false, matches)
	if err != nil {
		return reply, err
	}
	a.view.projectTier(id, "model", after.Model)
	reply["model"], reply["pending"], reply["confirmed"] = after.Model, before.Running, !before.Running
	if before.Running {
		reply["note"] = "Recorded. The next turn uses the new model."
	}
	return reply, nil
}

func (a *ControlsAPI) effort(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	level := effortLabel(strings.ToLower(strings.TrimSpace(body.Effort)))
	switch level {
	case "low", "medium", "high", "extra", "max", "ultracode":
	default:
		apiError(w, http.StatusBadRequest, "BAD_EFFORT")
		return
	}
	if !validControlID(body.ID) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	a.tierMu.Lock()
	defer a.tierMu.Unlock()
	ctx, cancel := context.WithTimeout(a.view.ctx, desktopReadBudget*3)
	defer cancel()
	before, err := a.readTier(ctx, body.ID, true)
	if err != nil {
		controlError(w, err)
		return
	}
	if before == nil {
		apiError(w, http.StatusNotFound, "NO_SUCH_SESSION")
		return
	}
	was := before.effortLabel()
	if was != level {
		err := a.changeEffort(ctx, body.ID, level, before)
		if err != nil {
			if errors.Is(err, cdp.ErrNoReply) {
				_, _ = a.readTier(ctx, body.ID, true)
			}
			if errors.Is(err, errTierVerify) {
				writeDiscoveryJSON(w, http.StatusConflict, map[string]any{
					"ok": false, "sync": true, "id": body.ID, "error": "VERIFY_FAILED", "was": optionalText(was),
				})
			} else {
				controlError(w, err)
			}
			return
		}
	}
	a.view.projectTier(body.ID, "effort", level)
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{
		"ok": true, "sync": true, "id": body.ID, "effort": level, "was": was,
		"unchanged": was == level, "confirmed": true,
	})
}

func (a *ControlsAPI) changeEffort(ctx context.Context, id, level string, before *sessionTier) error {
	ultra := level == "ultracode"
	if before.Ultracode && !ultra {
		// Check the second capability before changing the flag.
		if err := a.reader.Read(ctx, "setEffort", "read_tier", nil, id, false); err != nil {
			return err
		}
	}
	if before.Ultracode != ultra {
		if _, err := a.writeControl(ctx, "set_ultracode", id, ultra); err != nil {
			return err
		}
		if !ultra {
			// Confirm the flag cleared before setting a regular thinking level.
			if _, err := a.pollTier(ctx, id, false, func(t *sessionTier) bool { return !t.Ultracode }); err != nil {
				return err
			}
		}
	}
	if !ultra {
		cli := level
		if level == "extra" {
			cli = "xhigh"
		}
		if _, err := a.writeControl(ctx, "set_session_effort", id, cli); err != nil {
			return err
		}
	}
	_, err := a.pollTier(ctx, id, true, func(t *sessionTier) bool { return t.effortLabel() == level })
	return err
}

type slashCommand struct {
	Name         string  `json:"name"`
	Description  string  `json:"description"`
	ArgumentHint *string `json:"argumentHint,omitempty"`
	Builtin      *bool   `json:"builtin,omitempty"`
}

type commandFlight struct {
	done     chan struct{}
	expires  time.Time
	commands []slashCommand
	err      error
}

func (a *ControlsAPI) commandsFor(ctx context.Context, id string) ([]slashCommand, error) {
	a.commandsMu.Lock()
	now := time.Now()
	for key, entry := range a.commandsCache {
		if !entry.expires.IsZero() && !entry.expires.After(now) {
			delete(a.commandsCache, key)
		}
	}
	flight := a.commandsCache[id]
	if flight == nil {
		flight = &commandFlight{done: make(chan struct{})}
		a.commandsCache[id] = flight
		go a.loadCommands(id, flight)
	}
	a.commandsMu.Unlock()
	select {
	case <-flight.done:
		return flight.commands, flight.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (a *ControlsAPI) loadCommands(id string, flight *commandFlight) {
	ctx, cancel := context.WithTimeout(a.view.ctx, desktopReadBudget)
	defer cancel()
	flight.err = a.reader.Read(ctx, "getSupportedCommands", "read_commands", &flight.commands, id)
	if flight.err == nil && flight.commands == nil {
		flight.err = errors.New("command list unavailable")
	}
	a.commandsMu.Lock()
	defer a.commandsMu.Unlock()
	if flight.err != nil || len(flight.commands) == 0 && a.view.cfg != nil && a.view.cfg.Backend == config.BackendCLI {
		delete(a.commandsCache, id)
	} else {
		flight.expires = time.Now().Add(5 * time.Minute)
	}
	close(flight.done)
}

func (a *ControlsAPI) commands(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if !validControlID(id) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if _, ok := a.view.getSession(w, r.Context(), id, "NO_SUCH_SESSION"); !ok {
		return
	}
	commands, err := a.commandsFor(r.Context(), id)
	if err != nil {
		controlError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "commands": commands})
}

func (a *ControlsAPI) mode(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	if !validControlID(body.ID) || !slices.Contains([]string{"default", "acceptEdits", "plan", "bypassPermissions"}, body.Mode) ||
		body.Mode == "bypassPermissions" && body.Confirm != body.Mode {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	if _, ok := a.view.getSession(w, r.Context(), body.ID, "NO_SUCH_SESSION"); !ok {
		return
	}
	a.tierMu.Lock()
	defer a.tierMu.Unlock()
	ctx, cancel := context.WithTimeout(a.view.ctx, desktopReadBudget*2)
	defer cancel()
	var accepted *bool
	if err := a.writer.Write(ctx, "set_permission_mode", &accepted, body.ID, body.Mode); err != nil {
		if errors.Is(err, cdp.ErrNoReply) {
			_, _ = a.readTier(ctx, body.ID, false)
		}
		controlError(w, err)
		return
	}
	if accepted == nil {
		controlError(w, errors.New("permission change result unavailable"))
		return
	}
	var permissionMode *string
	if tier, err := a.readTier(ctx, body.ID, false); err == nil && tier != nil {
		permissionMode = tier.PermissionMode
		if permissionMode != nil {
			a.view.projectTier(body.ID, "mode", *permissionMode)
		}
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true, "accepted": *accepted, "permissionMode": permissionMode})
}

type fastSession struct {
	State        *string `json:"state"`
	Reason       *string `json:"reason"`
	Model        *string `json:"model"`
	Running      bool    `json:"running"`
	OffByCredits *bool   `json:"offByCredits,omitempty"`
}

func (s fastSession) on() bool {
	return s.State != nil && (*s.State == "on" || *s.State == "cooldown")
}

func (s fastSession) blocked() bool {
	return s.Reason != nil && *s.Reason != "" && *s.Reason != "sdk_opt_in_required" && *s.Reason != "pending"
}

func (s fastSession) summary() string {
	switch {
	case s.State == nil:
		return "unknown"
	case s.blocked():
		return "unavailable"
	case s.on():
		return "on"
	default:
		return "off"
	}
}

var fastReasonText = map[string]string{
	"free":                 "Fast mode requires a paid subscription.",
	"preference":           "Fast mode has been disabled by your organization.",
	"extra_usage_disabled": "Fast mode requires usage credits. Turn them on with /usage-credits.",
	"network_error":        "Fast mode is unavailable due to network connectivity issues.",
	"unknown":              "Fast mode is currently unavailable.",
	"not_first_party":      "Fast mode is only available when using the Anthropic API directly.",
	"disabled_by_env":      "Fast mode is unavailable here.",
	"model_not_allowed":    "Fast mode is not offered on this model.",
}

func (s fastSession) message() string {
	switch {
	case s.blocked():
		if note := fastReasonText[*s.Reason]; note != "" {
			return note
		}
		return "Fast mode is unavailable (" + *s.Reason + ")."
	case s.State != nil && *s.State == "cooldown":
		return "On, but paused after a rate limit. It resumes on its own."
	case s.Reason != nil && *s.Reason == "pending":
		return "Claude is still checking whether fast mode is available."
	default:
		return ""
	}
}

type fastInventory struct {
	Total    int
	Sessions map[string]fastSession
}

func (a *ControlsAPI) readFast(ctx context.Context) (fastInventory, error) {
	var inventory fastInventory
	err := a.reader.Read(ctx, "getAll", "read_fast_all", &inventory)
	return inventory, err
}

type fastStatusReply struct {
	fastSession
	OK          bool   `json:"ok"`
	Scope       string `json:"scope"`
	Loaded      bool   `json:"loaded"`
	On          bool   `json:"on"`
	Blocked     bool   `json:"blocked"`
	LoadedCount int    `json:"loadedCount"`
	Total       int    `json:"total"`
	Message     string `json:"message"`
	BasedOn     string `json:"basedOn,omitempty"`
	SessionID   string `json:"sessionId,omitempty"`
	At          *int64 `json:"at,omitempty"`
	FastMode    string `json:"fastMode,omitempty"`
	Agree       *int   `json:"agree,omitempty"`
	Disagree    *int   `json:"disagree,omitempty"`
}

func (a *ControlsAPI) fastStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
	defer cancel()
	inventory, err := a.readFast(ctx)
	if err != nil {
		controlError(w, err)
		return
	}
	rows, err := a.view.sessions.List(ctx, false)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "SESSIONS_UNAVAILABLE")
		return
	}
	activity := make(map[string]int64, len(rows))
	for _, row := range rows {
		activity[row.ID] = row.LastActivityAt
	}
	var best string
	count := 0
	for id, row := range inventory.Sessions {
		if row.State == nil {
			continue
		}
		count++
		if best == "" || activity[id] > activity[best] || (activity[id] == activity[best] && id < best) {
			best = id
		}
	}
	reply := fastStatusReply{OK: true, Scope: "global", Total: inventory.Total, LoadedCount: count}
	if best == "" {
		reply.Message = "No session has a live process right now. Open a session to check fast mode."
	} else {
		row := inventory.Sessions[best]
		agree := 0
		for _, session := range inventory.Sessions {
			if session.summary() == row.summary() {
				agree++
			}
		}
		disagree, at := count-agree, activity[best]
		reply.fastSession, reply.Loaded = row, true
		reply.On, reply.Blocked, reply.Message = row.on(), row.blocked(), row.message()
		reply.BasedOn, reply.SessionID, reply.At = best, best, &at
		reply.FastMode, reply.Agree, reply.Disagree = row.summary(), &agree, &disagree
	}
	writeDiscoveryJSON(w, http.StatusOK, reply)
}

func (a *ControlsAPI) setFast(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	if body.Fast == nil || (body.ID != "" && !validControlID(body.ID)) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	a.jobs.Start(w, r, "fast", func(ctx context.Context) (map[string]any, error) {
		return a.changeFast(ctx, body.ID, *body.Fast)
	})
}

func (a *ControlsAPI) changeFast(ctx context.Context, id string, want bool) (map[string]any, error) {
	a.fastMu.Lock()
	defer a.fastMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*desktopReadBudget)
	defer cancel()
	fields := map[string]any{"id": id, "scope": "global", "asked": want,
		"handle": nil, "borrowed": nil, "on": false, "loaded": false, "blocked": false,
		"state": nil, "reason": nil, "confirmed": false, "pending": false, "note": ""}
	inventory, err := a.readFast(ctx)
	if err != nil {
		return fields, err
	}
	handle := id
	if inventory.Sessions[id].State == nil {
		handle = ""
		for candidate, session := range inventory.Sessions {
			if session.State == nil {
				continue
			}
			current := inventory.Sessions[handle]
			if handle == "" || (current.Running && !session.Running) || (current.Running == session.Running && candidate < handle) {
				handle = candidate
			}
		}
		fields["borrowed"] = optionalText(handle)
	}
	if handle == "" {
		fields["note"] = "Open a session with a live process to change fast mode."
		return fields, errors.New("NO_LIVE_SESSION")
	}
	fields["handle"] = handle
	before := inventory.Sessions[handle]
	report := func(row fastSession) {
		fields["on"], fields["loaded"], fields["blocked"] = row.on(), row.State != nil, row.blocked()
		fields["state"], fields["reason"], fields["note"] = row.State, row.Reason, row.message()
	}
	report(before)
	optedIn := before.on() || (before.Reason != nil && *before.Reason != "sdk_opt_in_required")
	host, _ := a.reader.(interface{ UsesHost() bool })
	if (host == nil || !host.UsesHost()) && optedIn == want && before.on() == want {
		fields["confirmed"], fields["unchanged"] = true, true
		return fields, nil
	}
	out, err := a.writeControl(ctx, "set_fast_mode", handle, want)
	if err != nil {
		if errors.Is(err, cdp.ErrNoReply) {
			if read, readErr := a.readFast(ctx); readErr == nil && read.Sessions[handle].State != nil {
				report(read.Sessions[handle])
			}
		}
		if strings.HasPrefix(out, "THREW:") {
			fields["note"] = strings.TrimPrefix(out, "THREW:")
		}
		return fields, err
	}

	poll, stop := context.WithTimeout(ctx, 4*time.Second)
	defer stop()
	after := before
	for {
		next, err := a.readFast(poll)
		if err != nil && poll.Err() == nil {
			return fields, err
		}
		if row := next.Sessions[handle]; err == nil && row.State != nil {
			after = row
			if row.on() == want || fastStateChanged(before, row) || (want && row.blocked()) {
				break
			}
		}
		if !waitControl(poll, 300*time.Millisecond) {
			break
		}
	}
	report(after)
	confirmed := after.on() == want
	if want && !confirmed && after.blocked() {
		return fields, errors.New("FAST_UNAVAILABLE")
	}
	fields["confirmed"], fields["pending"] = confirmed, !confirmed
	if !confirmed {
		fields["note"] = "Claude Desktop accepted it. Fast mode can confirm after the next turn."
	}
	return fields, nil
}

func fastStateChanged(a, b fastSession) bool {
	// Every live handle has a state. Reasons may be absent.
	return *a.State != *b.State || (a.Reason == nil) != (b.Reason == nil) ||
		(a.Reason != nil && *a.Reason != *b.Reason)
}

// ModelNames lists Claude's models for the admin page, reading Claude when the cache is empty or stale.
func (a *ControlsAPI) ModelNames(ctx context.Context) []string {
	models, _ := a.loadModels(ctx, false)
	return append(append([]string{}, models.Models...), models.More...)
}

// compact sends the composer's built-in /compact command, as the desktop's
// "Compact session" does.
func (a *ControlsAPI) compact(w http.ResponseWriter, r *http.Request) {
	body, ok := decodeControlBody(w, r)
	if !ok {
		return
	}
	if !validControlID(body.ID) {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), desktopReadBudget)
	defer cancel()
	var reply struct {
		OK       bool
		Rejected bool
		Threw    bool
		Trust    bool
		Missing  string
	}
	err := a.writer.Write(ctx, "send_background", &reply, body.ID, "/compact")
	if err == nil && !reply.OK {
		switch {
		case reply.Missing != "":
			err = &desktop.InterfaceUnavailable{Name: reply.Missing}
		case reply.Trust:
			err = desktop.ErrWorkspaceTrust
		case reply.Rejected:
			err = desktop.ErrSendRejected
		default:
			err = errors.New("BRIDGE_ERROR")
		}
	}
	if err != nil {
		controlError(w, err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, map[string]any{"ok": true})
}
