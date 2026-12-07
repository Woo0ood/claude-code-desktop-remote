package httpapi

import (
	"context"
	"encoding/json"
	"testing"

	"ccdr/internal/config"
)

func startFields(t *testing.T, raw string) map[string]json.RawMessage {
	t.Helper()
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestStartIgnoresStaleDefaultModel(t *testing.T) {
	defaults := config.NewSessionDefaults{Model: "no such model !!", Effort: "high"}
	a := NewStartAPI(nil, NewModelsCache(t.TempDir()), func() config.NewSessionDefaults { return defaults }, nil, nil, nil)
	args, code := a.startOptions(startFields(t, `{"prompt":"hi"}`), true)
	if code != "" || args.Model != "" || args.Effort != "high" {
		t.Fatalf("code %q model %q effort %q", code, args.Model, args.Effort)
	}
	_, code = a.startOptions(startFields(t, `{"prompt":"hi","model":"no such model !!"}`), true)
	if code != "BAD_MODEL" {
		t.Fatalf("explicit bad model: code %q", code)
	}
}

func TestStartReadsDefaultsLive(t *testing.T) {
	rt := config.NewRuntime(&config.Config{})
	a := NewStartAPI(nil, NewModelsCache(t.TempDir()), rt.NewSession, nil, nil, nil)
	rt.SetNewSession(config.NewSessionDefaults{Effort: "max", Instructions: "用中文"})
	args, code := a.startOptions(startFields(t, `{"prompt":"hi"}`), true)
	if code != "" || args.Effort != "max" || args.Message != "hi\n\n用中文" {
		t.Fatalf("code %q effort %q message %q", code, args.Effort, args.Message)
	}
}

func TestPhoneStartDefaultsDropModelClaudeNoLongerOffers(t *testing.T) {
	rt := config.NewRuntime(&config.Config{})
	rt.SetNewSession(config.NewSessionDefaults{Model: "Opus 4.1", Effort: "high"})
	a := &ReadAPI{cfg: &config.Config{}, modelCache: NewModelsCache(t.TempDir())}
	a.SetRuntime(rt)
	got := a.startOptions(context.Background())
	if got == nil || got.Model != "" {
		t.Fatalf("stale default model offered to the phone: %+v", got)
	}
	if err := a.modelCache.Save(Models{Models: []string{"Opus 4.1"}, IDs: map[string]string{"Opus 4.1": "claude-opus-4-1"}}); err != nil {
		t.Fatal(err)
	}
	if got := a.startOptions(context.Background()); got == nil || got.Model != "Opus 4.1" {
		t.Fatalf("offered model not used: %+v", got)
	}
}
