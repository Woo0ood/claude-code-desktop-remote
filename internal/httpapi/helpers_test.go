package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// postControl sends a JSON POST to one of the controls routes and decodes the reply.
func postControl(t *testing.T, api *ControlsAPI, path, body string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	handler := api.Routes()["POST "+path]
	if handler == nil {
		t.Fatalf("no route for %s", path)
	}
	handler(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}
