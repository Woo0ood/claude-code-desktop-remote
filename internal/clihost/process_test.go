package clihost

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/httpapi"
)

func fakeManager(t *testing.T) *Manager {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CCDR_FAKE_EXECUTABLE", exe)
	t.Setenv("CLAUDECODE", "nested")
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "parent")
	home := t.TempDir()
	t.Setenv("CCDR_FAKE_CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	command := filepath.Join(home, "fake-claude")
	// The parent waits for the child, so the race runtime's exit sleep is unnecessary.
	wrapper := "#!/bin/sh\nexport GORACE=\"${GORACE:+$GORACE }atexit_sleep_ms=0\"\nexec \"$CCDR_FAKE_EXECUTABLE\" -test.run=^TestFakeClaude$ -- \"$@\"\n"
	if err := os.WriteFile(command, []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}
	m, err := New(&config.Config{
		Home: home, ClaudeConfigDir: filepath.Join(home, ".claude"),
		CLI: config.CLISettings{Command: command, IdleMinutes: 30, AutoContinue: true},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.close)
	return m
}

func TestFakeClaude(t *testing.T) {
	i := slices.Index(os.Args, "--")
	if i < 0 {
		return
	}
	if _, ok := os.LookupEnv("CLAUDECODE"); ok {
		os.Exit(10)
	}
	if _, ok := os.LookupEnv("CLAUDE_CODE_ENTRYPOINT"); ok {
		os.Exit(11)
	}
	args := os.Args[i+1:]
	if len(args) == 2 && (args[0] == "fake-tool" || args[0] == "fake-tool-leaf") {
		runFakeTool(args[0], args[1])
	}

	if slices.Equal(args, []string{"--version"}) {
		fmt.Println("2.1.328 (Claude Code)")
		os.Exit(0)
	}
	if slices.Equal(args, []string{"agents", "--json"}) {
		dir := os.Getenv("CCDR_FAKE_CLAUDE_CONFIG_DIR")
		_ = os.MkdirAll(dir, 0o700)
		fakeAppend(filepath.Join(dir, "agents.log"), []byte("agents"))
		listing := os.Getenv("CCDR_FAKE_AGENTS")
		switch listing {
		case "unsupported":
			os.Exit(20)
		case "timeout":
			time.Sleep(30 * time.Second)
		}
		fmt.Println(listing)
		os.Exit(0)
	}
	if !slices.Contains(args, "--permission-prompt-tool=stdio") || !slices.Contains(args, "--replay-user-messages") {
		os.Exit(12)
	}
	if os.Getenv("CLAUDE_CODE_ENABLE_SDK_FILE_CHECKPOINTING") != "1" {
		os.Exit(21)
	}
	fake := fakeCLI{
		args: args, dir: os.Getenv("CCDR_FAKE_CLAUDE_CONFIG_DIR"), out: json.NewEncoder(os.Stdout),
		connectors: map[string]string{"plugin:github:github": "failed", "disabled": "disabled",
			"pending": "pending", "auth": "needs-auth", "ccdr": "connected"},
	}
	sessionFlag := slices.Index(args, "--session-id")
	if sessionFlag < 0 {
		sessionFlag = slices.Index(args, "--resume")
	}
	if sessionFlag < 0 {
		os.Exit(16)
	}
	fake.sessionID = args[sessionFlag+1]
	if reported := os.Getenv("CCDR_FAKE_FORK_INIT_ID"); reported != "" && slices.Contains(args, "--fork-session") {
		fake.sessionID = reported
	}
	fake.loadHistory()
	for i, arg := range args {
		if arg == "--add-dir" && i+1 < len(args) {
			fake.additionalDirs = append(fake.additionalDirs, args[i+1])
		}
	}
	input := bufio.NewScanner(os.Stdin)
	input.Buffer(make([]byte, 4096), maxLine)
	if !input.Scan() {
		os.Exit(13)
	}
	var req fakeInput
	if json.Unmarshal(input.Bytes(), &req) != nil || req.Type != "control_request" || req.Request.Subtype != "initialize" {
		os.Exit(13)
	}
	if err := os.MkdirAll(fake.dir, 0o700); err != nil {
		os.Exit(15)
	}
	argv, _ := json.Marshal(args)
	fakeAppend(filepath.Join(fake.dir, "argv.jsonl"), argv)
	if gate := os.Getenv("CCDR_FAKE_HANDSHAKE_GATE"); gate != "" {
		waitForFakeGate(gate)
	}
	fmt.Println("invalid JSON")
	if os.Getenv("CCDR_FAKE_FORK_INIT_ID") != "" && slices.Contains(args, "--fork-session") {
		fake.initTurn()
	}
	fastState, fastReason := fake.fastState()
	fake.reply(req.ID, map[string]any{
		"claude_code_version": "2.1.328",
		"fast_mode_state":     fastState, "fast_mode_disabled_reason": fastReason,
		"models": []map[string]string{
			{"value": "default", "resolvedModel": "claude-opus-5-5"},
			{"value": "sonnet", "resolvedModel": "claude-sonnet-4-6"},
			{"value": "opus", "resolvedModel": "claude-opus-5-5"},
			{"value": "haiku", "resolvedModel": "claude-haiku-4-5-20251001"},
			{"value": "sonnet[old]", "resolvedModel": "claude-sonnet-4-5"},
			{"value": "alias-only"},
		},
		"commands": []command{{Name: "help", Description: "Show help", Builtin: true}},
	})
	for input.Scan() {
		var req fakeInput
		if json.Unmarshal(input.Bytes(), &req) != nil {
			os.Exit(14)
		}
		fake.receive(req, input.Bytes())
	}
	os.Exit(0)
}

func TestCLIEnv(t *testing.T) {
	host := []string{
		"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SDK_HAS_HOST_AUTH_REFRESH",
		"CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION", "CLAUDE_CODE_SESSION_ATTENDED",
		"CLAUDE_CODE_MESSAGING_SOCKET", "CLAUDE_CODE_MESSAGING_TOKEN", "CLAUDE_CODE_HOST_SESSION_ID",
		"CLAUDE_CODE_HOST_SHORT_SCRATCHPAD", "CLAUDE_CODE_HOST_SHORT_TEMP_DIRS", "CLAUDE_CODE_EXECPATH",
		"CLAUDE_PID", "CLAUDE_CODE_CHILD_NOTES_DIR", "CLAUDE_AGENT_SDK_VERSION",
		"CLAUDE_AGENT_SDK_MCP_NO_PREFIX", "CLAUDE_CODE_DESKTOP_APP_VERSION",
		"CLAUDE_CODE_STARTUP_FAILURE_RESULTS", "CLAUDE_CODE_EMIT_STARTUP_TIMING", "CLAUDE_EFFORT",
	}
	for i := range host {
		host[i] += "=host"
	}
	for _, configDir := range []string{"", "CLAUDE_CONFIG_DIR=", "CLAUDE_CONFIG_DIR=/some/path=custom"} {
		want := []string{"ANTHROPIC_BASE_URL=https://example.invalid", "CLAUDE_CODE_USE_BEDROCK=1", "CLAUDECODE_OTHER=keep"}
		if configDir != "" {
			want = append(want, configDir)
		}
		cmd := &exec.Cmd{Env: append(slices.Clone(want), host...)}
		if got := cliEnv(cmd); !slices.Equal(got, want) {
			t.Errorf("child environment = %v, want %v", got, want)
		}
	}
}

func TestCLIHealthDuringStartup(t *testing.T) {
	m := fakeManager(t)
	gate := filepath.Join(t.TempDir(), "allow-initialize")
	t.Setenv("CCDR_FAKE_HANDSHAKE_GATE", gate)
	m.SetDefaults(func() config.NewSessionDefaults {
		return config.NewSessionDefaults{Model: "sonnet", Effort: "low"}
	})
	ctx, cancel := context.WithTimeout(t.Context(), fakeWaitLimit)
	done := make(chan struct{})
	go func() { defer close(done); m.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	waitFor(t, func() bool {
		_, err := os.Stat(filepath.Join(m.configDir, "argv.jsonl"))
		return err == nil
	})
	reader := desktop.NewHostReader(m, nil)
	if up, state := reader.Status(ctx); !up || state.State != "ok" {
		t.Fatalf("status while initialize is blocked = %t, %+v", up, state)
	}
	var defaults config.NewSessionDefaults
	if err := reader.ReadJSON(ctx, "LocalSessions", "read_start_defaults", &defaults); err != nil ||
		defaults.Model != "sonnet" || defaults.Effort != "low" {
		t.Fatalf("start defaults while initialize is blocked = %+v, %v", defaults, err)
	}
	short, stop := context.WithTimeout(ctx, 30*time.Millisecond)
	defer stop()
	if _, err := reader.ModelIDs(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("short model read returned %v", err)
	}
	cfg := &config.Config{Home: t.TempDir(), Backend: config.BackendCLI}
	view := httpapi.NewReadAPI(ctx, cfg, m.transcripts, reader, nil, nil, nil, nil, m.logger)
	models := httpapi.NewControlsAPI(view, nil, reader, reader, nil).Routes()["GET /api/models"]
	rec := httptest.NewRecorder()
	models(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/models", nil))
	var response struct {
		httpapi.Models
		Unavailable string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil || rec.Code != http.StatusOK ||
		response.Models.Models == nil || len(response.Models.Models) != 0 || response.Unavailable != "" {
		t.Fatalf("models before initialize returned %d %s (%v)", rec.Code, rec.Body.String(), err)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var commands []command
	if err := reader.Read(ctx, "getSupportedCommands", "read_commands", &commands); err != nil ||
		len(commands) != 1 || commands[0].Name != "help" {
		t.Fatalf("commands after initialize = %+v, %v", commands, err)
	}
	if ids, err := reader.ModelIDs(ctx); err != nil || !slices.Contains(ids, "claude-sonnet-4-6") {
		t.Fatalf("models after initialize = %v, %v", ids, err)
	}
}

func TestCLIHealthRechecksAfterLaunchFailure(t *testing.T) {
	m := fakeManager(t)
	ctx := t.Context()
	checkHealth := func() {
		t.Helper()
		health, err := m.Health(ctx)
		if err != nil || health.Version != "2.1.328" || !health.Capabilities["start"] {
			t.Fatalf("Health = %+v, %v", health, err)
		}
	}
	checkHealth()
	executable := m.cliSettings().Command
	away := executable + ".away"
	if err := os.Rename(executable, away); err != nil {
		t.Fatal(err)
	}
	checkHealth()
	if err := m.handshakeProbe(ctx); err == nil {
		t.Fatal("started a missing command")
	}
	if _, err := m.Health(ctx); !errors.Is(err, cdp.ErrUnavailable) {
		t.Fatalf("Health after failed launch = %v", err)
	}
	reader := desktop.NewHostReader(m, nil)
	var defaults config.NewSessionDefaults
	if err := reader.ReadJSON(ctx, "LocalSessions", "read_start_defaults", &defaults); err != nil {
		t.Fatalf("start defaults with missing command = %v", err)
	}
	var commands []command
	if err := reader.Read(ctx, "getSupportedCommands", "read_commands", &commands); err != nil || commands == nil || len(commands) != 0 {
		t.Fatalf("commands with missing command = %+v, %v", commands, err)
	}
	if err := os.Rename(away, executable); err != nil {
		t.Fatal(err)
	}
	checkHealth()
}

func TestProbeFakeCLI(t *testing.T) {
	m := fakeManager(t)
	version, err := m.Probe(t.Context())
	if err != nil || version != "2.1.328 (Claude Code)" {
		t.Fatalf("Probe = %q, %v", version, err)
	}
	health, err := m.Health(t.Context())
	if err != nil || health.Version != "2.1.328" || !health.Capabilities["start"] {
		t.Fatalf("Health = %+v, %v", health, err)
	}
	data, err := os.ReadFile(filepath.Join(m.configDir, "argv.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	if err := json.Unmarshal(data, &args); err != nil {
		t.Fatal(err)
	}
	arg := func(flag string) string {
		t.Helper()
		i := slices.Index(args, flag)
		if i < 0 || i+1 >= len(args) {
			t.Fatalf("missing %s value in %v", flag, args)
		}
		return args[i+1]
	}
	var config struct {
		MCPServers map[string]struct {
			Type, Command string
			Args          []string
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(arg("--mcp-config")), &config); err != nil {
		t.Fatal(err)
	}
	server := config.MCPServers["ccdr"]
	if server.Type != "stdio" || !filepath.IsAbs(server.Command) || server.Command != os.Getenv("CCDR_FAKE_EXECUTABLE") ||
		!slices.Equal(server.Args, []string{"mcp-plan"}) || len(config.MCPServers) != 1 {
		t.Fatalf("unexpected MCP config: %+v", config)
	}
	const tool = "mcp__ccdr__update_plan"
	if !slices.Contains(strings.Fields(arg("--allowedTools")), tool) {
		t.Fatalf("plan tool is missing from --allowedTools: %v", args)
	}
	prompt := arg("--append-system-prompt")
	if !strings.Contains(prompt, tool) || !strings.Contains(prompt, `{"advance":true}`) ||
		!strings.Contains(prompt, "Before ending the turn, make one final update marking every finished step completed") ||
		!strings.Contains(prompt, `{"done":[1,2,3]}`) {
		t.Fatalf("plan instructions are missing from --append-system-prompt: %q", prompt)
	}
	if slices.Contains(args, "--strict-mcp-config") {
		t.Fatalf("--strict-mcp-config would disable the user's MCP servers: %v", args)
	}
}

func TestProbeMissingCLI(t *testing.T) {
	m := fakeManager(t)
	var logs bytes.Buffer
	m.logger = log.New(&logs, "", 0)
	command := m.cliSettings().Command
	if _, err := m.Probe(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Use a fresh version check after removing the fake executable.
	if err := os.Remove(command); err != nil {
		t.Fatal(err)
	}
	m.versionCheck = nil
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct{ command, message, diagnostic string }{
		{command, "Claude Code was not found at " + command, "fork/exec " + command},
		{"missing-fake-claude", "Claude Code was not found on PATH", "executable file not found in $PATH"},
	} {
		m.cliSettings = func() config.CLISettings { return config.CLISettings{Command: tc.command} }
		if _, err := m.Probe(t.Context()); err == nil || err.Error() != tc.message {
			t.Errorf("probe %q = %v, want %q", tc.command, err, tc.message)
		}
		if !strings.Contains(logs.String(), tc.diagnostic) {
			t.Errorf("missing raw diagnostic %q in %s", tc.diagnostic, logs.String())
		}
	}
}

func TestReadLinesRecoversAfterOversize(t *testing.T) {
	input := strings.NewReader(strings.Repeat("x", maxLine+1) + "\n{\"type\":\"result\"}\n")
	var lines []string
	readLines(input, maxLine, func(line []byte) bool {
		lines = append(lines, string(line))
		return true
	})
	if !slices.Equal(lines, []string{`{"type":"result"}`}) {
		t.Fatalf("got %d lines, wanted one result", len(lines))
	}
}

func TestProcessArgs(t *testing.T) {
	r := record{CLISessionID: uuid(), Model: "sonnet", Effort: "low", PermissionMode: "plan", AdditionalDirs: []string{"/tmp/example"}}
	for _, tc := range []struct {
		resume resumeOptions
		flag   string
	}{{resumeOptions{}, "--session-id"}, {resumeOptions{id: r.CLISessionID}, "--resume"}} {
		args := processArgs(r, tc.resume)
		want := []string{"--model", "sonnet", "--effort", "low", "--permission-mode", "plan", "--add-dir", "/tmp/example", tc.flag, r.CLISessionID}
		if !slices.Equal(args[len(args)-len(want):], want) {
			t.Fatalf("arguments = %v", args)
		}
	}
}

func TestReapIdleChild(t *testing.T) {
	m := fakeManager(t)
	var logs bytes.Buffer
	m.logger = log.New(&logs, "", 0)
	id := uuid()
	s := &liveSession{record: record{
		SessionID: "local_" + id, CLISessionID: id, CWD: t.TempDir(),
	}}
	m.records[s.record.SessionID] = s
	p, err := m.ensureProcess(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(31 * time.Minute)
	m.reap(now)
	m.reap(now)
	select {
	case <-p.done:
	case <-time.After(fakeWaitLimit):
		t.Fatal("idle process survived reaping")
	}
	if got := logs.String(); got != "stopped idle Claude Code process for "+id[:8]+" after 31 min\n" {
		t.Fatalf("idle process log = %q", got)
	}
	if s.processCrashed {
		t.Fatal("normal idle reap set the crash notice")
	}
}
