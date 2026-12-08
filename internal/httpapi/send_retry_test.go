package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/config"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
)

type retryDesktop struct {
	sendDesktop
	transcript string
	writes     int
}

func (*retryDesktop) Check(context.Context) error { return nil }

func (*retryDesktop) State(context.Context, string) (desktop.SendState, error) {
	return desktop.SendState{}, nil
}

func (*retryDesktop) Held(context.Context, string) (desktop.HeldInput, error) {
	return desktop.HeldInput{Known: true}, nil
}

func (*retryDesktop) ReserveSend(context.Context, string, time.Duration) (string, error) {
	return "desktop-process", nil
}

func (d *retryDesktop) Deliver(_ context.Context, _ string, body, _, _ string) error {
	d.writes++
	if d.writes < 3 {
		return desktop.ErrSendRejected
	}
	file, err := os.OpenFile(d.transcript, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = fmt.Fprintf(file, "{\"type\":\"user\",\"timestamp\":%q,\"message\":{\"role\":\"user\",\"content\":%q}}\n", time.Now().Format(time.RFC3339Nano), body)
	return err
}

func TestDesktopExplicitRetryRespectsOutboxDeduplication(t *testing.T) {
	ctx, home := t.Context(), t.TempDir()
	const session = "local_test-session"
	records := filepath.Join(home, "claude-code-sessions", "account", "org")
	project := filepath.Join(home, "projects", "test")
	for _, dir := range []string{records, project} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(records, session+".json"), []byte(`{"sessionId":"local_test-session","cliSessionId":"cli-session"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	bridge := &retryDesktop{transcript: filepath.Join(project, "cli-session.jsonl")}
	if err := os.WriteFile(bridge.transcript, []byte("{\"type\":\"system\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	read := &ReadAPI{ctx: ctx, sessions: sessions.New(home, home), cfg: &config.Config{Backend: config.BackendDesktop}, logger: log.New(io.Discard, "", 0)}
	send, err := OpenSend(home, read, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	send.bridge = bridge

	const cmid = "test-cmid"
	type reply struct {
		status         int
		JobID, Error   string
		Again, Already bool
		Failed         bool
		Result         *SendResult
	}
	post := func(device, retry string) reply {
		body, _ := json.Marshal(sendInput{ID: session, Text: "one Desktop message", CMID: cmid, RetryJobID: retry})
		request := httptest.NewRequestWithContext(auth.WithDevice(ctx, auth.Device{ID: device}), http.MethodPost, "/api/send", strings.NewReader(string(body)))
		request.Header.Set("X-Baton-Client", "test-tab")
		response := httptest.NewRecorder()
		send.postSend(response, request)
		got := reply{status: response.Code}
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
			t.Error(err)
		}
		return got
	}
	first := post("owner", "")
	if first.status != http.StatusAccepted || first.JobID == "" {
		t.Fatalf("admit = %+v", first)
	}
	if pending := post("owner", first.JobID); pending.status != http.StatusAccepted || !pending.Again || pending.JobID != first.JobID {
		t.Fatalf("pending duplicate = %+v", pending)
	}
	send.processSession(ctx, session)
	if failed := post("owner", ""); failed.status != http.StatusServiceUnavailable || !failed.Failed || failed.JobID != first.JobID || failed.Error != "BRIDGE_REJECTED" {
		t.Fatalf("plain duplicate of failed send = %+v", failed)
	}
	if other := post("other", first.JobID); other.status != http.StatusNotFound {
		t.Fatalf("retry from another device = %+v", other)
	}

	var retries [2]reply
	var group sync.WaitGroup
	for i := range retries {
		group.Go(func() { retries[i] = post("owner", first.JobID) })
	}
	group.Wait()
	second := retries[0].JobID
	if second == "" || second == first.JobID || retries[1].JobID != second ||
		retries[0].status != http.StatusAccepted || retries[1].status != http.StatusAccepted || retries[0].Again == retries[1].Again {
		t.Fatalf("concurrent retries = %+v", retries)
	}
	send.processSession(ctx, session)
	if replay := post("owner", first.JobID); replay.status != http.StatusServiceUnavailable || !replay.Failed || replay.JobID != second {
		t.Fatalf("stale retry of failed replacement = %+v", replay)
	}

	third := post("owner", second)
	if third.status != http.StatusAccepted || third.JobID == "" || third.JobID == second {
		t.Fatalf("retry of second refusal = %+v", third)
	}
	send.processSession(ctx, session)
	if delivered := post("owner", third.JobID); delivered.status != http.StatusOK || !delivered.Already ||
		delivered.JobID != third.JobID || delivered.Result == nil || !delivered.Result.Confirmed {
		t.Fatalf("retry of delivered send = %+v", delivered)
	}
	if bridge.writes != 3 {
		t.Fatalf("Desktop got %d writes, want 3", bridge.writes)
	}
}
