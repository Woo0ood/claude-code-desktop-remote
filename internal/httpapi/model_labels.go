package httpapi

import (
	"path/filepath"
	"strings"

	"ccdr/internal/config"
	"ccdr/internal/store"
)

// claudeDesktopModelLabels reads the label overrides in Claude Desktop's config library,
// written when CC Switch attaches a third-party inference provider ("Configure Third-Party
// Inference"). Each routed model can carry the name the desktop shows for it, e.g.
// claude-fable-5 -> deepseek-v4.1-flash. Without such a config there are no overrides.
func claudeDesktopModelLabels(appDir string) map[string]string {
	if appDir == "" {
		return nil
	}
	library := filepath.Join(appDir, "configLibrary")
	var meta struct {
		AppliedID string `json:"appliedId"`
	}
	if store.ReadJSON(filepath.Join(library, "_meta.json"), &meta) != nil || meta.AppliedID == "" {
		return nil
	}
	// The id names a file inside the library: refuse anything that is not one plain file name.
	if meta.AppliedID == "." || meta.AppliedID == ".." || strings.ContainsAny(meta.AppliedID, `/\`) {
		return nil
	}
	var entry struct {
		InferenceModels []struct {
			Name          string `json:"name"`
			LabelOverride string `json:"labelOverride"`
		} `json:"inferenceModels"`
	}
	if store.ReadJSON(filepath.Join(library, meta.AppliedID+".json"), &entry) != nil {
		return nil
	}
	labels := make(map[string]string, len(entry.InferenceModels))
	for _, model := range entry.InferenceModels {
		name, label := strings.TrimSpace(model.Name), strings.TrimSpace(model.LabelOverride)
		if name != "" && label != "" {
			labels[name] = label
		}
	}
	if len(labels) == 0 {
		return nil
	}
	return labels
}

// applyModelLabels renames catalog labels to the overrides so the picker shows the same
// name as the desktop. Models sharing an override label collapse to one entry; the
// overridden names stay resolvable back to their model ID.
func applyModelLabels(models Models, labels map[string]string) Models {
	if len(labels) == 0 || len(models.IDs) == 0 {
		return models
	}
	byKey := make(map[string]string, len(labels))
	for name, label := range labels {
		byKey[modelKey(name)] = label
	}
	out := Models{Models: []string{}, More: []string{}, IDs: make(map[string]string, len(models.IDs)), At: models.At}
	seen := make(map[string]bool, len(models.IDs))
	for i, label := range append(append([]string{}, models.Models...), models.More...) {
		id := models.IDs[label]
		name := label
		if override, ok := byKey[modelKey(id)]; ok {
			name = override
		}
		// Keep the catalog's own label resolvable, for clients that saved it before the override.
		out.IDs[label] = id
		if seen[name] {
			continue
		}
		seen[name] = true
		out.IDs[name] = id
		if i < len(models.Models) {
			out.Models = append(out.Models, name)
		} else {
			out.More = append(out.More, name)
		}
	}
	return out
}

// modelLabels are the name overrides for the desktop CCDR reads; the CLI handshake names its own models.
func (a *ReadAPI) modelLabels() map[string]string {
	if a.cfg == nil || a.cfg.Backend == config.BackendCLI {
		return nil
	}
	return claudeDesktopModelLabels(a.cfg.ClaudeAppDir)
}
