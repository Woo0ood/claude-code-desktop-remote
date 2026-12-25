package httpapi

import (
	"context"
	"reflect"
	"testing"
)

type captureWriter struct {
	script string
	args   []any
}

func (w *captureWriter) Write(_ context.Context, script string, out any, args ...any) error {
	w.script, w.args = script, args
	if f := reflect.ValueOf(out).Elem().FieldByName("OK"); f.IsValid() && f.CanSet() {
		f.SetBool(true)
	}
	return nil
}

func TestCompactSendsCompactCommand(t *testing.T) {
	w := &captureWriter{}
	api := NewControlsAPI(nil, nil, nil, nil, w)
	code, out := postControl(t, api, "/api/compact", `{"id":"local_abc"}`)
	if code != 200 || out["ok"] != true {
		t.Fatalf("status %d body %v", code, out)
	}
	if w.script != "send_background" || len(w.args) != 2 || w.args[0] != "local_abc" || w.args[1] != "/compact" {
		t.Fatalf("wrote %s %v", w.script, w.args)
	}
	if code, _ := postControl(t, api, "/api/compact", `{"id":" "}`); code != 400 {
		t.Fatalf("blank id status %d", code)
	}
}
