package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ccdr/internal/config"
)

func writeModelLabelConfig(t *testing.T, appDir, appliedID, body string) {
	t.Helper()
	dir := filepath.Join(appDir, "configLibrary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "_meta.json"), []byte(`{"appliedId":"`+appliedID+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, appliedID+".json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeDesktopModelLabelsReadsAppliedConfig(t *testing.T) {
	appDir := t.TempDir()
	if got := claudeDesktopModelLabels(appDir); got != nil {
		t.Fatalf("labels without configLibrary = %v", got)
	}
	writeModelLabelConfig(t, appDir, "route-1", `{"inferenceModels":[
		{"name":"claude-fable-5","labelOverride":"deepseek-v4.1-flash"},
		{"name":"claude-opus-5","labelOverride":" "},
		{"name":"claude-sonnet-5"}]}`)
	got := claudeDesktopModelLabels(appDir)
	if len(got) != 1 || got["claude-fable-5"] != "deepseek-v4.1-flash" {
		t.Fatalf("labels = %v", got)
	}
}

func TestClaudeDesktopModelLabelsRejectsAnAppliedIDOutsideTheLibrary(t *testing.T) {
	appDir := t.TempDir()
	dir := filepath.Join(appDir, "configLibrary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	body := `{"inferenceModels":[{"name":"claude-fable-5","labelOverride":"deepseek-v4.1-flash"}]}`
	if err := os.WriteFile(filepath.Join(appDir, "outside.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"../outside", "..", ".", `sub\route`, "sub/route"} {
		meta, err := json.Marshal(map[string]string{"appliedId": id})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "_meta.json"), meta, 0o600); err != nil {
			t.Fatal(err)
		}
		if got := claudeDesktopModelLabels(appDir); got != nil {
			t.Fatalf("appliedId %q gave labels from outside the library: %v", id, got)
		}
	}
}

func TestApplyModelLabelsRenamesAndKeepsOldLabelsResolvable(t *testing.T) {
	catalog := modelCatalog([]string{"claude-fable-5", "claude-opus-5", "claude-sonnet-5"}, time.UnixMilli(1))
	if catalog.IDs["Fable 5"] != "claude-fable-5" {
		t.Fatalf("catalog = %+v", catalog)
	}
	labels := map[string]string{"claude-fable-5": "deepseek-v4.1-flash", "claude-opus-5": "deepseek-v4.1-flash"}
	got := applyModelLabels(catalog, labels)
	if len(got.Models) != 2 || got.Models[0] != "deepseek-v4.1-flash" || got.Models[1] != "Sonnet 5" {
		t.Fatalf("models = %v", got.Models)
	}
	if got.IDs["deepseek-v4.1-flash"] != "claude-fable-5" || got.IDs["Opus 5"] != "claude-opus-5" {
		t.Fatalf("ids = %v", got.IDs)
	}
	for value, want := range map[string]string{
		"deepseek-v4.1-flash": "claude-fable-5",
		"Fable 5":             "claude-fable-5",
		"Opus 5":              "claude-opus-5",
		"Sonnet 5":            "claude-sonnet-5",
	} {
		if id := catalogModel(value, got); id != want {
			t.Fatalf("catalogModel(%q) = %q, want %q", value, id, want)
		}
	}
}

func TestModelsCacheShowsLabelOverridesWithoutChangingStoredCatalog(t *testing.T) {
	appDir := t.TempDir()
	writeModelLabelConfig(t, appDir, "route-1", `{"inferenceModels":[{"name":"claude-fable-5","labelOverride":"deepseek-v4.1-flash"}]}`)
	c := NewModelsCache(t.TempDir())
	c.labels = func() map[string]string { return claudeDesktopModelLabels(appDir) }
	if err := c.Save(modelCatalog([]string{"claude-fable-5", "claude-opus-5"}, time.UnixMilli(1))); err != nil {
		t.Fatal(err)
	}
	if got := c.Names(); len(got) != 2 || got[0] != "deepseek-v4.1-flash" || got[1] != "Opus 5" {
		t.Fatalf("names = %v", got)
	}
	if !c.Resolves("deepseek-v4.1-flash") || !c.Resolves("Fable 5") {
		t.Fatal("override label or old label did not resolve")
	}
	raw := c.Read()
	if raw.IDs["deepseek-v4.1-flash"] != "claude-fable-5" {
		t.Fatalf("read ids = %v", raw.IDs)
	}
}

func TestModelsResponseCarriesLabelOverrides(t *testing.T) {
	appDir, home := t.TempDir(), t.TempDir()
	writeModelLabelConfig(t, appDir, "route-1", `{"inferenceModels":[{"name":"claude-fable-5","labelOverride":"deepseek-v4.1-flash"}]}`)
	view := &ReadAPI{ctx: context.Background(), cfg: &config.Config{Home: home, ClaudeAppDir: appDir}, modelCache: NewModelsCache(home)}
	view.modelCache.labels = view.modelLabels
	controls := NewControlsAPI(view, nil, fakeCatalog{"claude-fable-5", "claude-opus-5"}, nil, nil)
	rec := httptest.NewRecorder()
	controls.models(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/api/models", nil))
	var resp struct {
		Models []string          `json:"models"`
		Labels map[string]string `json:"labels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	if len(resp.Models) != 2 || resp.Models[0] != "deepseek-v4.1-flash" || resp.Models[1] != "Opus 5" {
		t.Fatalf("models = %v", resp.Models)
	}
	if resp.Labels["claude-fable-5"] != "deepseek-v4.1-flash" {
		t.Fatalf("labels = %v", resp.Labels)
	}
}
