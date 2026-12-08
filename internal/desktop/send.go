package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"ccdr/internal/pagejs"
)

var (
	ErrSendRejected           = errors.New("BRIDGE_REJECTED")
	ErrBridgeWrite            = errors.New("BRIDGE_ERROR")
	ErrNoSession              = errors.New("NO_SUCH_SESSION")
	ErrSendUnwritten          = errors.New("send reservation closed")
	ErrSessionFolderMissing   = errors.New("BAD_CWD")
	ErrSessionActiveElsewhere = errors.New("SESSION_ACTIVE_ELSEWHERE")
	// ErrWorkspaceTrust: Claude refuses to send into a folder whose workspace trust was never approved.
	// Nothing was written.
	ErrWorkspaceTrust = errors.New("workspace trust required")
)

type SendAttemptState string

const (
	SendNeverStarted SendAttemptState = "never-started"
	SendFinished     SendAttemptState = "finished"
)

type SendState struct {
	Running  bool
	Turn     bool
	Held     bool
	Activity string
}

func (s SendState) Busy() bool { return s.Running || s.Turn }

type HeldInput struct {
	Known   bool
	UUIDs   []string
	Pending int
	Process string
}

type SendBridge struct {
	writer *Writer
}

func NewSendBridge(writer *Writer) *SendBridge { return &SendBridge{writer: writer} }

func (b *SendBridge) Check(ctx context.Context) error {
	if b.writer.reader.host != nil {
		return nil
	}
	_, err := b.writer.reader.checked(ctx)
	return err
}

func (b *SendBridge) State(ctx context.Context, id string) (SendState, error) {
	var reply struct {
		SendState
		Missing string
		Exists  bool
	}
	err := b.writer.reader.Read(ctx, "getSession", "read_send_state", &reply, id)
	if err != nil {
		return SendState{}, err
	}
	if reply.Missing != "" {
		return SendState{}, &InterfaceUnavailable{Name: reply.Missing}
	}
	if !reply.Exists {
		return SendState{}, ErrNoSession
	}
	return reply.SendState, nil
}

func (b *SendBridge) Held(ctx context.Context, id string) (HeldInput, error) {
	if r := b.writer.reader; r.host != nil {
		var reply heldRead
		err := r.hostScript(ctx, "", "read_held_uuids", &reply, id)
		if err == nil && !reply.ManagerKnown {
			err = ErrManagerUnknown
		}
		return reply.HeldInput, err
	}
	checked, err := b.writer.reader.checked(ctx)
	if err != nil {
		return HeldInput{}, err
	}
	return checked.manager.held(ctx, checked.target, id)
}

// ReserveSend installs a capability to enter the bridge once. The reservation
// stays in Claude's main process when CCDR exits or loses its WebSocket.
func (b *SendBridge) ReserveSend(ctx context.Context, token string, retention time.Duration) (string, error) {
	var reply struct {
		Reserved bool
		Process  string
	}
	if err := b.writer.Write(ctx, "guard_send_attempt", &reply, "reserve", token, retention.Milliseconds()); err != nil {
		return "", err
	}
	if !reply.Reserved {
		return "", ErrSendUnwritten
	}
	return reply.Process, nil
}

// RecoverSend atomically closes a reservation that has never been dispatched.
func (b *SendBridge) RecoverSend(ctx context.Context, token string) (SendAttemptState, error) {
	var state SendAttemptState
	err := b.writer.Write(ctx, "guard_send_attempt", &state, "recover", token)
	return state, err
}

// Deliver uses the two-argument background path or the addressed next lane.
// The main-process guard claims the reservation before entering the renderer.
func (b *SendBridge) Deliver(ctx context.Context, id, body, uuid, token string) error {
	script, args := "send_background", []any{id, body}
	if uuid != "" {
		script, args = "send_queued", append(args, uuid)
	}
	if r := b.writer.reader; r.host != nil {
		var reply sendReply
		hostArgs := append([]any{token, script}, args...)
		if err := r.hostScript(ctx, writeScripts[script].capability, "deliver_send", &reply, hostArgs...); err != nil {
			return err
		}
		_, err := reply.result()
		return err
	}
	checked, err := b.writer.reader.checked(ctx)
	if err != nil {
		return err
	}
	guard, err := pagejs.Render("guard_send_attempt", "deliver", token)
	if err != nil {
		return err
	}
	var reply sendReply
	err = evalScript(ctx, checked, func(ctx context.Context, expr string) (json.RawMessage, error) {
		return checked.target.Evaluate(ctx, "(function(run){return "+guard+"})(()=>("+expr+"))")
	}, writeScripts[script], nil, script, &reply, args...)
	if err != nil {
		return err
	}
	_, err = reply.result()
	return err
}

// AddDirectory lets the session read and write in dir, as "Add folder" in Claude does, for that session only.
func (b *SendBridge) AddDirectory(ctx context.Context, id, dir string) error {
	_, err := b.call(ctx, "add_directories", id, []string{dir})
	return err
}

func (b *SendBridge) Cancel(ctx context.Context, id, uuid string) (bool, error) {
	return b.call(ctx, "cancel_queued", id, uuid)
}

func (b *SendBridge) Steer(ctx context.Context, id, uuid string) (bool, error) {
	ok, err := b.call(ctx, "send_steered_now", id, uuid)
	var missing *InterfaceUnavailable
	if errors.As(err, &missing) && missing.Name == "sendSteeredNow" {
		return false, nil // The older Desktop uses promote and interrupt.
	}
	return ok, err
}

func (b *SendBridge) Promote(ctx context.Context, id, uuid string) (bool, error) {
	return b.call(ctx, "promote_queued", id, uuid)
}

func (b *SendBridge) Interrupt(ctx context.Context, id string) error {
	_, err := b.call(ctx, "interrupt_session", id)
	return err
}

type sendReply struct {
	OK        bool
	Rejected  bool
	Threw     bool
	Unwritten bool
	Trust     bool
	Missing   string
}

func (b *SendBridge) call(ctx context.Context, script string, args ...any) (bool, error) {
	var reply sendReply
	if err := b.writer.Write(ctx, script, &reply, args...); err != nil {
		return false, err
	}
	return reply.result()
}

func (reply sendReply) result() (bool, error) {
	switch {
	case reply.Unwritten:
		return false, ErrSendUnwritten
	case reply.Trust:
		return false, ErrWorkspaceTrust
	case reply.Missing != "":
		return false, &InterfaceUnavailable{Name: reply.Missing}
	case reply.Threw:
		// An exception can arrive after the Desktop method changed state.
		return false, ErrBridgeWrite
	case reply.Rejected:
		return false, ErrSendRejected
	default:
		return reply.OK, nil
	}
}
