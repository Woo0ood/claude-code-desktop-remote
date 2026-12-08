package clihost

import (
	"context"
	"encoding/json"
	"fmt"

	"ccdr/internal/desktop"
)

// Script answers a named page script using CLI state.
func (m *Manager) Script(ctx context.Context, name string, args ...any) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "read_model_catalog" || name == "read_commands" {
		if err := m.waitForCatalog(ctx); err != nil {
			return nil, err
		}
	}
	if value, ok := m.readScript(name, args); ok {
		return json.Marshal(value)
	}
	var value any
	var err error
	id := argString(args, 0)
	switch name {
	case "read_context_usage":
		value, err = m.contextUsage(ctx, id)
	case "read_task_output":
		value = m.taskOutput(id, argString(args, 1))
	case "stop_background_task":
		value, err = m.stopTask(ctx, id, argString(args, 1))
	case "start_session":
		value, err = m.startSession(ctx, args)
	case "guard_send_attempt":
		value = m.guardSend(args)
	case "deliver_send":
		value, err = m.deliver(ctx, args)
	case "send_background", "send_queued":
		value, err = m.send(ctx, name, args)
	case "cancel_queued", "promote_queued", "send_steered_now":
		value = m.changeQueue(ctx, name, id, argString(args, 1))
	case "interrupt_session", "stop_session":
		value = m.halt(ctx, id, name == "stop_session")
	case "ccdr_halt":
		hard := len(args) > 1 && args[1] == true
		value, err = m.haltSession(ctx, id, hard)
	case "respond_permission":
		value = m.respond(ctx, id, args)
	case "set_session_model", "set_session_effort", "set_permission_mode":
		value, err = m.setSession(ctx, name, id, argString(args, 1))
	case "ccdr_archive":
		force := len(args) > 1 && args[1] == true
		err = m.archive(ctx, id, force)
	case "ccdr_rename":
		err = m.rename(id, args)
	default:
		return nil, &desktop.InterfaceUnavailable{Name: name}
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(value)
}

func argString(args []any, index int) string {
	if index >= len(args) {
		return ""
	}
	s, _ := args[index].(string)
	return s
}

func decodeArg(args []any, index int, out any) error {
	if index >= len(args) {
		return fmt.Errorf("missing argument %d", index)
	}
	data, err := json.Marshal(args[index])
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func jsonString(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		// Script replies are composed of records and values decoded from JSON.
		panic(err)
	}
	return string(data)
}

func (m *Manager) session(id string) *liveSession {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.records[id]
}
