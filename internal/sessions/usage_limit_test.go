package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLatestUsageLimit(t *testing.T) {
	config := t.TempDir()
	cwd := t.TempDir()
	dir := filepath.Join(config, "projects", slugFor(cwd))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	store := New(t.TempDir(), config)
	row := Session{CLIID: "session", CWD: cwd}
	path := filepath.Join(dir, row.CLIID+".jsonl")
	const limit = `{"type":"assistant","error":"rate_limit","quotaLimits":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1500},"uuid":"limit"}`
	metadata := `{"type":"summary","summary":"` + strings.Repeat("s", 150<<10) + `"}`
	for _, tc := range []struct {
		name, last string
		want       UsageLimit
		incomplete bool
	}{
		{"metadata spanning blocks", metadata + "\n", UsageLimit{"limit", 1500}, false},
		{"sidechain", `{"type":"assistant","isSidechain":true}` + "\n", UsageLimit{"limit", 1500}, false},
		{"new user", `{"type":"user"}` + "\n", UsageLimit{}, false},
		{"new assistant", `{"type":"assistant","quotaLimits":{"resetsAt":"invalid"}}` + "\n", UsageLimit{}, false},
		{"partial user", `{"type":"user",`, UsageLimit{}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(limit+"\n"+tc.last), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := store.LatestUsageLimit(t.Context(), row)
			if got.UsageLimit != tc.want || tc.incomplete != (err != nil) {
				t.Fatalf("latest usage limit = %+v, %v, want %+v", got, err, tc.want)
			}
		})
	}
}
