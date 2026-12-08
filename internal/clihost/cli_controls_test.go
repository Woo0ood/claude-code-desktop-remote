package clihost

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

func cliPost(t *testing.T, handler http.HandlerFunc, path string, body any, status int, out any) {
	t.Helper()
	ctx := auth.WithDevice(t.Context(), auth.Device{ID: "fake-device"})
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, strings.NewReader(jsonString(body)))
	req.Header.Set("X-Baton-Client", "fake-client")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("POST %s: got %d %s, want %d", path, rec.Code, rec.Body.String(), status)
	}
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("decode %s: %v", rec.Body.String(), err)
		}
	}
}

func TestCLIConnectors(t *testing.T) {
	m := fakeManager(t)
	id := startFake(t, m, "list connectors")
	reader := desktop.NewHostReader(m, nil)
	routes := httpapi.NewMCPAPI(reader, desktop.NewWriter(reader)).Routes()
	list := func(want map[string]string) {
		t.Helper()
		var reply struct{ Connectors []map[string]any }
		assertGET(t, routes["GET /api/ext/mcp"], "/api/ext/mcp?id="+id, 200, &reply)
		got := make(map[string]string)
		for _, server := range reply.Connectors {
			name, _ := server["name"].(string)
			got[name], _ = server["status"].(string)
			var count any
			if name == "plugin:github:github" {
				count = float64(1)
			}
			if !reflect.DeepEqual(server, map[string]any{"name": name, "status": got[name], "toolCount": count}) {
				t.Fatalf("unexpected connector fields: %v", server)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("connectors = %v, want %v", got, want)
		}
	}
	want := map[string]string{"plugin:github:github": "failed", "disabled": "disabled", "pending": "unknown", "auth": "signIn"}
	list(want)
	for path, name := range map[string]string{"/api/ext/mcp/reconnect": "plugin:github:github", "/api/ext/mcp/enable": "disabled"} {
		var reply map[string]any
		cliPost(t, routes["POST "+path], path, map[string]any{"id": id, "name": name, "on": true}, 200, &reply)
		if !reflect.DeepEqual(reply, map[string]any{"ok": true, "queued": false}) {
			t.Fatalf("%s response = %v", path, reply)
		}
		want[name] = "connected"
		list(want)
	}
	if got := script(t, m, "reconnect_connector", id, "auth"); got != `{"signIn":true}` {
		t.Fatal(got)
	}
	for _, name := range []string{"missing", "ccdr"} {
		if got := script(t, m, "enable_connector", id, name); got != `{"refused":true}` {
			t.Fatal(got)
		}
	}
	requests := readFakeInputs(t, m)
	controls := make(map[string]string)
	for _, input := range requests {
		r := input.Request
		if r.Subtype == "mcp_reconnect" || r.Subtype == "mcp_toggle" {
			controls[r.ServerName] = r.Subtype
			if r.Subtype == "mcp_toggle" && (r.Enabled == nil || !*r.Enabled) {
				t.Fatalf("toggle request = %+v", r)
			}
		}
	}
	if !reflect.DeepEqual(controls, map[string]string{"plugin:github:github": "mcp_reconnect", "disabled": "mcp_toggle", "auth": "mcp_reconnect", "missing": "mcp_toggle"}) {
		t.Fatalf("MCP controls = %v", controls)
	}
}

func TestCLIReadsStoppedSessionWithoutLaunching(t *testing.T) {
	m := fakeManager(t)
	t.Setenv("CCDR_FAKE_HISTORY", "1")
	id := startFake(t, m, "read this")
	waitRecord(t, m, id, func(s *liveSession) bool { return s.record.CompletedTurns == 1 && !s.running() })
	target := readFakeInputs(t, m)[0].UUID
	reader := desktop.NewHostReader(m, nil)
	mcpPath := "/api/ext/mcp"
	readConnectors := func(m *Manager) connectorList {
		t.Helper()
		reader := desktop.NewHostReader(m, nil)
		list := httpapi.NewMCPAPI(reader, desktop.NewWriter(reader)).Routes()["GET "+mcpPath]
		var reply connectorList
		assertGET(t, list, mcpPath+"?id="+id, 200, &reply)
		return reply
	}
	live := readConnectors(m)
	if len(live.Connectors) != 4 || live.NotRunning {
		t.Fatalf("live connector list = %+v", live)
	}
	if _, err := m.haltSession(t.Context(), id, true); err != nil {
		t.Fatal(err)
	}
	if got := readConnectors(m); !reflect.DeepEqual(got, live) {
		t.Fatalf("cached connector list = %+v, want %+v", got, live)
	}
	reloaded, err := New(&config.Config{Home: m.home, ClaudeConfigDir: m.configDir, CLI: m.cliSettings()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.close)
	if got := readConnectors(reloaded); !reflect.DeepEqual(got, live) {
		t.Fatalf("reloaded connector list = %+v, want %+v", got, live)
	}
	// Records created before connector caching have no snapshot.
	legacy := reloaded.session(id).record
	legacy.Connectors = nil
	reloaded.session(id).record = legacy
	if got := readConnectors(reloaded); !got.NotRunning || got.Connectors == nil || len(got.Connectors) != 0 {
		t.Fatalf("unobserved connector state = %+v", got)
	}
	path := "/api/ext/rewind/can"
	route := httpapi.NewRewindAPI(m.transcripts, reader, desktop.NewWriter(reader)).Routes()["GET "+path]
	var eligibility struct{ Can bool }
	assertGET(t, route, path+"?id="+id+"&uuid="+target, 200, &eligibility)
	if !eligibility.Can {
		t.Fatal("transcript prompt is missing from rewind eligibility")
	}
	argv, err := os.ReadFile(filepath.Join(m.configDir, "argv.jsonl"))
	if err != nil || strings.Count(string(argv), "\n") != 1 {
		t.Fatalf("session reads launched a CLI process: %s, %v", argv, err)
	}
	if m.versionCheck != nil || reloaded.versionCheck != nil {
		t.Fatal("session reads ran the CLI version probe")
	}
}

func TestCLIFastModeGlobal(t *testing.T) {
	m := fakeManager(t)
	first, second := startFake(t, m, "hold"), startFake(t, m, "second")
	reader := desktop.NewHostReader(m, nil)
	cfg := &config.Config{Home: m.home, Backend: config.BackendCLI}
	view := httpapi.NewReadAPI(t.Context(), cfg, m.transcripts, reader, nil, platform.Current(), nil, func() string { return "test" }, m.logger)
	routes := httpapi.NewControlsAPI(view, httpapi.NewJobs(view), reader, reader, desktop.NewWriter(reader)).Routes()
	type fastReply struct {
		Scope, State, Reason, Message string
		Loaded, On, Blocked           bool
		LoadedCount                   int
	}
	read := func() fastReply {
		t.Helper()
		var reply fastReply
		assertGET(t, routes["GET /api/fast"], "/api/fast", 200, &reply)
		return reply
	}
	if got := read(); !got.Loaded || got.LoadedCount != 2 || got.Scope != "global" || got.On || got.Blocked || got.Reason != fastOptInRequired {
		t.Fatalf("initial fast state = %+v", got)
	}
	cliPost(t, routes["POST /api/fast"], "/api/fast", map[string]any{"id": first, "fast": true}, http.StatusAccepted, nil)
	for _, id := range []string{first, second} {
		waitRecord(t, m, id, func(s *liveSession) bool { return s.proc.fast.State == "on" })
	}
	third := startFake(t, m, "third")
	waitRecord(t, m, third, func(s *liveSession) bool {
		return s.record.CompletedTurns == 1 && s.proc.fast.State == "on"
	})
	reloaded, err := New(&config.Config{
		Home: m.home, ClaudeConfigDir: m.configDir, CLI: m.cliSettings(),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.close)
	fourth := startFake(t, reloaded, "after server restart")
	waitRecord(t, reloaded, fourth, func(s *liveSession) bool {
		return s.record.CompletedTurns == 1 && s.proc.fast.State == "on"
	})
	if got := script(t, m, "set_fast_mode", first, false); got != `"OK"` {
		t.Fatal(got)
	}
	for _, id := range []string{first, second, third} {
		waitRecord(t, m, id, func(s *liveSession) bool { return s.proc.fast.State == "off" })
	}
	if got := read(); got.On || got.Blocked || got.LoadedCount != 3 {
		t.Fatalf("disabled fast state = %+v", got)
	}

	// The latest system init can report an account constraint that was absent
	// from initialize. A newly launched CLI also reports it at handshake time.
	if err := os.WriteFile(filepath.Join(m.configDir, "fast-blocked"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := script(t, m, "send_background", third, "report fast state"); got != `{"ok":true}` {
		t.Fatal(got)
	}
	waitRecord(t, m, third, func(s *liveSession) bool {
		return s.record.CompletedTurns == 2 && s.proc.fast.Reason == "extra_usage_disabled"
	})
	blocked := startFake(t, m, "hold")
	waitRecord(t, m, blocked, func(s *liveSession) bool { return s.proc.fast.Reason == "extra_usage_disabled" })
	if _, err := m.transcripts.List(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if got := read(); got.On || !got.Blocked || got.Reason != "extra_usage_disabled" || !strings.Contains(got.Message, "/usage-credits") {
		t.Fatalf("blocked fast state = %+v", got)
	}
}
