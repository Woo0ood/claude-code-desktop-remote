package httpapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAboutReportsClaudeVersion(t *testing.T) {
	for _, tc := range []struct {
		name string
		read func(context.Context) (string, error)
		want string
	}{
		{"known", func(context.Context) (string, error) { return "2.1.0", nil }, `{"ok":true,"claude":"2.1.0"}`},
		{"failed", func(context.Context) (string, error) { return "", errors.New("no claude") }, `{"ok":true}`},
		{"unset", nil, `{"ok":true}`},
	} {
		a := &ReadAPI{}
		if tc.read != nil {
			a.SetClaudeVersion(tc.read)
		}
		w := httptest.NewRecorder()
		a.about(w, httptest.NewRequest("GET", "/api/about", nil))
		if got := strings.TrimSpace(w.Body.String()); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}
