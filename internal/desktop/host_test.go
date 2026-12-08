package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestDesktopReaderRejectsUnregisteredScript(t *testing.T) {
	err := NewReader(0, nil).Read(context.Background(), "", "unknown", nil)
	if err == nil || !strings.Contains(err.Error(), "unregistered read-only desktop script") {
		t.Fatalf("Read returned %v", err)
	}
}

type testHost struct {
	script string
	args   []any
}

func (h *testHost) Health(context.Context) (Health, error) {
	return Health{Version: "2.1.328", Capabilities: map[string]bool{"getSession": true, "sendMessage": true}}, nil
}

func (h *testHost) Script(_ context.Context, name string, args ...any) (json.RawMessage, error) {
	h.script, h.args = name, args
	switch name {
	case "read_running_all":
		return json.RawMessage(`"{\"local_1\":{\"running\":true}}"`), nil
	case "send_queued", "deliver_send":
		return json.RawMessage(`{"ok":true}`), nil
	case "read_model_catalog":
		return json.RawMessage(`{"managerKnown":true,"ids":["sonnet"]}`), nil
	}
	return nil, &InterfaceUnavailable{Name: name}
}

func TestHostReaderWriterDispatch(t *testing.T) {
	ctx := t.Context()
	host := &testHost{}
	reader := NewHostReader(host, nil)
	writer := NewWriter(reader)
	var state map[string]struct{ Running bool }
	if err := reader.ReadJSON(ctx, "getSession", "read_running_all", &state, []string{"local_1"}); err != nil || !state["local_1"].Running {
		t.Fatalf("read state = %+v, %v", state, err)
	}
	if ids, err := reader.ModelIDs(ctx); err != nil || !slices.Equal(ids, []string{"sonnet"}) {
		t.Fatalf("ModelIDs = %v, %v", ids, err)
	}
	var reply sendReply
	if err := writer.Write(ctx, "send_queued", &reply, "local_1", "hi", "uuid"); err != nil || !reply.OK || host.script != "send_queued" {
		t.Fatalf("write = %+v, %v", reply, err)
	}
	if err := NewSendBridge(writer).Deliver(ctx, "local_1", "hi", "uuid", "token"); err != nil || host.script != "deliver_send" {
		t.Fatalf("deliver = %s, %v", host.script, err)
	}
	if !reflect.DeepEqual(host.args, []any{"token", "send_queued", "local_1", "hi", "uuid"}) {
		t.Fatalf("deliver args = %v", host.args)
	}
	var missing *InterfaceUnavailable
	if err := reader.Read(ctx, "searchSessions", "search_sessions", nil); !errors.As(err, &missing) || missing.Name != "searchSessions" {
		t.Fatalf("unsupported capability = %v", err)
	}
	if err := reader.Read(ctx, "", "unknown", nil); err == nil || host.script != "deliver_send" {
		t.Fatalf("unregistered read reached host: %v", err)
	}
	if err := writer.Write(ctx, "unknown", nil); err == nil || host.script != "deliver_send" {
		t.Fatalf("unregistered write reached host: %v", err)
	}
	if err := writer.Write(ctx, "open_row_menu", nil); !errors.Is(err, ErrWindowRequired) {
		t.Fatalf("window write = %v", err)
	}
	ui := newUI(writer, nil, nil)
	if !ui.Idle() {
		t.Fatal("CLI has an idle gate")
	}
	if err := ui.Run(ctx, nil); !errors.As(err, &missing) || missing.Name != "window" {
		t.Fatalf("window operation = %v", err)
	}
	if gone, err := reader.DialogGone(ctx, "", ""); err != nil || !gone {
		t.Fatalf("DialogGone = %v, %v", gone, err)
	}
}
