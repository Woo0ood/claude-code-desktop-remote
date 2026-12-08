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
	case "read_resume_state":
		m.mu.Lock()
		value = m.resumeStateLocked()
		m.mu.Unlock()
	case "arm_resume":
		var armed *bool
		if decodeArg(args, 1, &armed) != nil || armed == nil {
			value = map[string]string{"status": "changed"}
		} else {
			value, err = m.armResume(id, *armed)
		}
	case "can_rewind":
		value, err = m.canRewind(ctx, id, rewindTarget(args))
	case "rewind_session":
		value, err = m.rewind(ctx, id, rewindTarget(args))
	case "undo_rewind":
		value, err = m.undoRewind(ctx, id)
	case "fork_session":
		value, err = m.fork(ctx, id, rewindTarget(args))
	case "read_connectors":
		value, err = m.connectors(ctx, id)
	case "reconnect_connector", "enable_connector":
		value, err = m.changeConnector(ctx, name, id, argString(args, 1))
	case "set_fast_mode":
		var on bool
		if decodeArg(args, 1, &on) != nil {
			value = "THREW:BAD_REQUEST"
		} else if err := m.setFast(ctx, id, on); err != nil {
			value = "THREW:" + prefix(err.Error(), 200)
		} else {
			value = "OK"
		}
	case "read_repository_session":
		value = m.repositorySession(ctx, id)
	case "list_session_directory":
		value, err = m.listSessionDirectory(ctx, id, argString(args, 1))
	case "search_sessions":
		value, err = m.searchSessions(ctx, id, args)
	case "read_context_usage":
		value = m.contextUsage(ctx, id)
	case "read_plan_usage":
		value = m.readPlanUsage(ctx)
	case "add_directories":
		value = m.addDirectories(ctx, id, args)
	case "read_task_output":
		value = m.taskOutput(id, argString(args, 1))
	case "stop_background_task":
		value, err = m.stopTask(ctx, id, argString(args, 1))
	case "start_session":
		value, err = m.startSession(ctx, args)
	case "create_scratch":
		value, err = m.createScratch()
	case "guard_send_attempt":
		value = m.guardSend(args)
	case "deliver_send":
		value, err = m.deliver(ctx, args)
	case "send_background", "send_queued":
		value, err = m.send(ctx, name, args)
	case "cancel_queued", "promote_queued", "send_steered_now":
		value, err = m.changeQueue(ctx, name, id, argString(args, 1))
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

func rewindTarget(args []any) string {
	var id string
	_ = decodeArg(args, 1, &id)
	return id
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
