package clihost

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strings"
)

func allowRuleSuggestions(suggestions []map[string]any) []map[string]any {
	updates := []map[string]any{}
	for _, suggestion := range suggestions {
		if suggestion["type"] == "addRules" && suggestion["behavior"] == "allow" {
			updates = append(updates, suggestion)
		}
	}
	return updates
}

func (p pendingPermission) clientView() pendingPermission {
	p.Suggestions = allowRuleSuggestions(p.Suggestions)
	return p
}

func (m *Manager) respond(ctx context.Context, id string, args []any) string {
	var expected pendingPermission
	var patch map[string]any
	if decodeArg(args, 1, &expected) != nil || decodeArg(args, 3, &patch) != nil {
		return "changed"
	}
	decision := argString(args, 2)
	s := m.session(id)
	if s == nil {
		return "unreadable"
	}
	s.op.Lock()
	defer s.op.Unlock()
	m.mu.Lock()
	i := slices.IndexFunc(s.pending, func(p pendingPermission) bool { return p.RequestID == expected.RequestID })
	p := s.proc
	if i < 0 || p == nil || p.stopping() || !reflect.DeepEqual(s.pending[i].clientView(), expected) {
		m.mu.Unlock()
		return "changed"
	}
	pending := s.pending[i]
	m.mu.Unlock()
	response, mode := permissionResponse(pending, decision, patch)
	if response == nil {
		return "response-error"
	}
	if err := p.write(ctx, map[string]any{
		"type":     "control_response",
		"response": map[string]any{"subtype": "success", "request_id": expected.RequestID, "response": response},
	}); err != nil {
		return "response-error"
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s.pending = slices.DeleteFunc(s.pending, func(p pendingPermission) bool { return p.RequestID == expected.RequestID })
	if mode != "" {
		r := s.record
		r.PermissionMode = mode
		m.logRecord(s, r)
	}
	return "submitted"
}

func permissionResponse(p pendingPermission, decision string, patch map[string]any) (map[string]any, string) {
	switch decision {
	case "deny":
		reason, _ := patch["_feedbackMessage"].(string)
		if reason == "" {
			reason = "The user doesn't want to proceed with this tool use."
		}
		return map[string]any{"behavior": "deny", "message": reason}, ""
	case "once", "always":
	default:
		return nil, ""
	}

	input := maps.Clone(p.Input)
	for key, value := range patch {
		if !strings.HasPrefix(key, "_") {
			input[key] = value
		}
	}
	response := map[string]any{"behavior": "allow", "updatedInput": input}
	if mode, _ := patch["_targetMode"].(string); p.ToolName == "ExitPlanMode" && (mode == "default" || mode == "acceptEdits") {
		response["updatedPermissions"] = []map[string]any{{"type": "setMode", "mode": mode, "destination": "session"}}
		return response, mode
	}
	if decision == "always" {
		updates := allowRuleSuggestions(p.Suggestions)
		if len(updates) == 0 {
			return nil, ""
		}
		response["updatedPermissions"] = updates
	}
	return response, ""
}
