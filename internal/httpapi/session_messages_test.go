package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"ccdr/internal/sessions"
)

func TestSessionMessagesView(t *testing.T) {
	home := t.TempDir()
	record := filepath.Join(home, "claude-code-sessions", "account", "org", "local_example.json")
	log := filepath.Join(home, "projects", "cwd", "one.jsonl")
	for path, body := range map[string]string{
		record: `{"sessionId":"local_example","cliSessionId":"one","cwd":"cwd"}`,
		log:    `{"type":"assistant","timestamp":"2026-12-08T10:00:00Z","message":{"role":"assistant","content":[{"type":"text","text":"hello"}]}}` + "\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := ReadAPI{sessions: sessions.New(home, home), jobs: map[string]cachedJobs{}}
	read := func(query string) sessions.Transcript {
		r := httptest.NewRequest("GET", "/api/session/local_example?limit=60"+query, nil)
		r.SetPathValue("id", "local_example")
		w := httptest.NewRecorder()
		a.sessionDetail(w, r)
		var response struct {
			Transcript sessions.Transcript
			Meta       SlimSession
		}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || w.Code != 200 || response.Meta.ID != "local_example" || len(response.Transcript.Messages) != 1 {
			t.Fatalf("bad response: %v %s", err, w.Body)
		}
		return response.Transcript
	}
	quick := read("&view=messages")
	if len(a.jobs) != 0 {
		t.Fatal("messages view scanned background tasks")
	}
	full := read("")
	if len(a.jobs) != 1 || !reflect.DeepEqual(full, quick) {
		t.Fatal("default details lost enrichment or messages changed")
	}
}
