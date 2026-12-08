package clihost

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"ccdr/internal/desktop"
)

func TestScriptReplies(t *testing.T) {
	m := fakeManager(t)
	cliID := uuid()
	id := "local_" + cliID
	m.records[id] = &liveSession{
		record:      record{SessionID: id, CLISessionID: cliID, Title: "Session", CWD: "/tmp/project", PermissionMode: "plan", LastActivityAt: 42},
		turnRunning: true,
		queue:       []userMessage{{uuid: "held-id"}},
	}
	ctx := t.Context()
	cases := []struct {
		name        string
		args        []any
		stringReply bool
		want        string
	}{
		{"read_send_state", []any{id}, false, `{"exists":true,"running":true,"turn":true,"held":true,"activity":"42"}`},
		{"read_send_state", []any{"missing"}, false, `{"exists":false}`},
		{"read_halt_state", []any{id, true}, false, `{"found":true,"running":true,"turn":true,"title":"Session","archived":false}`},
		{"read_background_tasks", []any{id}, false, `[]`},
		{"read_background_tasks", []any{"missing"}, false, `null`},
		{"read_pending", []any{[]string{id, "missing"}}, true, `{"` + id + `":[]}`},
		{"read_running_all", []any{[]string{id}}, true, `{"` + id + `":{"running":true,"summary":null}}`},
		{"scrape_sidebar", nil, true, `{"sessions":[{"id":"` + id + `","title":"Session","status":"running","awaiting":false,"running":true,"unread":false,"errored":false,"archived":false,"group":"(none)"}],"groups":[],"blocker":null,"active":""}`},
		{"read_start_defaults", nil, true, `{"model":null,"effort":null}`},
		{"read_commands", []any{id}, false, `[]`},
		{"read_model_catalog", nil, false, `{"managerKnown":false,"ids":[]}`},
		{"read_detected_projects", nil, false, `{"scratchAvailable":true,"projects":[{"cwd":"/tmp/project","name":"project"}]}`},
		{"read_held_uuids", []any{id}, false, `{"managerKnown":true,"known":true,"pending":1,"uuids":["held-id"],"process":"` + m.identity + `"}`},
		{"read_tier", []any{id, true}, false, `{"model":"","effort":"","getEffort":null,"running":true,"ultracode":false,"permissionMode":"plan"}`},
		{"read_extras", []any{id}, true, `{"prs":[],"chips":[],"permissionMode":"plan"}`},
		{"start_session", []any{map[string]any{"cwd": t.TempDir(), "useWorktree": true}}, false, `{"refused":true}`},
		{"send_background", []any{"missing", "hello"}, false, `{"rejected":true}`},
		{"cancel_queued", []any{id, "held-id"}, false, `{"ok":true}`},
		{"interrupt_session", []any{id}, false, `{"ok":true}`},
		{"stop_session", []any{id}, false, `"ok"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := m.Script(ctx, tc.name, tc.args...)
			if err != nil {
				t.Fatal(err)
			}
			if tc.stringReply {
				var s string
				if err := json.Unmarshal(raw, &s); err != nil {
					t.Fatal(err)
				}
				raw = []byte(s)
			}
			var got, want any
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got %s, want %s", raw, tc.want)
			}
		})
	}
	for _, name := range []string{"read_dialog", "read_start_chip", "start_chip"} {
		_, err := m.Script(ctx, name, id)
		var missing *desktop.InterfaceUnavailable
		if !errors.As(err, &missing) || missing.Name != name {
			t.Fatalf("%s returned %v", name, err)
		}
	}
}

func TestDetectedProjectsUseProjectRoots(t *testing.T) {
	m := fakeManager(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)

	repo := filepath.Join(home, "repo")
	managed := filepath.Join(home, "managed")
	plain := filepath.Join(home, "plain")
	linked := filepath.Join(home, "linked-checkout")
	linkedSubdir := filepath.Join(linked, "subdir")
	gitDir := filepath.Join(repo, ".git", "worktrees", "linked-checkout")
	for _, dir := range []string{gitDir, linkedSubdir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(linked, ".git"), "gitdir: "+gitDir+"\n")
	writeFixture(t, filepath.Join(gitDir, "gitdir"), filepath.Join(linked, ".git")+"\n")
	writeFixture(t, filepath.Join(gitDir, "commondir"), "../..\n")

	scratch := filepath.Join(m.home, "cli", "scratch", "scratch-test")
	for _, r := range []record{
		{CWD: repo, LastActivityAt: 10},
		{CWD: plain, LastActivityAt: 20},
		{CWD: filepath.Join(managed, ".claude", "worktrees", "ccdr-test"), OriginCWD: managed + "/./", LastActivityAt: 30},
		{CWD: plain + "/./", LastActivityAt: 40},
		{CWD: linkedSubdir, LastActivityAt: 50},
		{CWD: scratch, OriginCWD: scratch, LastActivityAt: 60},
		{CWD: filepath.Join(scratch, "subdir"), OriginCWD: managed, LastActivityAt: 70},
	} {
		r.CLISessionID = uuid()
		r.SessionID = "local_" + r.CLISessionID
		m.records[r.SessionID] = &liveSession{record: r}
	}
	got, err := m.Script(t.Context(), "read_detected_projects")
	if err != nil {
		t.Fatal(err)
	}
	want := jsonString(map[string]any{
		"scratchAvailable": true,
		"projects": []map[string]string{
			{"cwd": repo, "name": "repo"},
			{"cwd": plain, "name": "plain"},
			{"cwd": managed, "name": "managed"},
		},
	})
	if string(got) != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestSendReservation(t *testing.T) {
	m := fakeManager(t)
	ctx := t.Context()
	run := func(name string, args ...any) string {
		t.Helper()
		raw, err := m.Script(ctx, name, args...)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := run("guard_send_attempt", "reserve", "recover", time.Minute.Milliseconds()); got == `{"reserved":false}` {
		t.Fatal("reservation failed")
	}
	if got := run("guard_send_attempt", "recover", "recover"); got != `"never-started"` {
		t.Fatal(got)
	}
	if got := run("deliver_send", "recover", "send_background", "missing", "hello"); got != `{"unwritten":true}` {
		t.Fatal(got)
	}
	run("guard_send_attempt", "reserve", "deliver", time.Minute.Milliseconds())
	if got := run("deliver_send", "deliver", "send_background", "missing", "hello"); got != `{"rejected":true}` {
		t.Fatal(got)
	}
	if got := run("deliver_send", "deliver", "send_background", "missing", "hello"); got != `{"threw":true}` {
		t.Fatal(got)
	}
	if got := run("guard_send_attempt", "recover", "deliver"); got != `"finished"` {
		t.Fatal(got)
	}
}

func TestHostReadsPendingAndExtrasWithoutHandshake(t *testing.T) {
	m := fakeManager(t)
	id := "local_" + uuid()
	m.records[id] = &liveSession{record: record{SessionID: id, PermissionMode: "plan"}}
	reader := desktop.NewHostReader(m, nil)
	var pending map[string][]pendingPermission
	if err := reader.ReadJSON(t.Context(), "respondToToolPermission", "read_pending", &pending, []string{id}); err != nil ||
		pending[id] == nil || len(pending[id]) != 0 {
		t.Fatalf("pending = %+v, %v", pending, err)
	}
	var extras struct{ PermissionMode string }
	if err := reader.ReadJSON(t.Context(), "getSession", "read_extras", &extras, id); err != nil || extras.PermissionMode != "plan" {
		t.Fatalf("extras = %+v, %v", extras, err)
	}
}
