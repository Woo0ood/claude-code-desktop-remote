package httpapi

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"ccdr/internal/store"
)

// Models is the cleaned content of the local state/models.json picker cache.
type Models struct {
	Models []string          `json:"models"`
	More   []string          `json:"more"`
	IDs    map[string]string `json:"ids"`
	At     *int64            `json:"at"`
}

// ModelsCache reads the same file for discovery and bootstrap. An unreadable
// cache falls back to the most recent valid snapshot held by this reader.
type ModelsCache struct {
	path string
	mu   sync.Mutex
	last Models
	// labels names the overrides applied when the catalog is read, so the stored cache stays raw.
	labels func() map[string]string
}

func NewModelsCache(home string) *ModelsCache {
	return newModelsCache(home, "models.json")
}

func newModelsCache(home, name string) *ModelsCache {
	return &ModelsCache{
		path: filepath.Join(home, "state", name),
		last: Models{Models: []string{}, More: []string{}, IDs: map[string]string{}},
	}
}

func (c *ModelsCache) Read() Models {
	c.mu.Lock()
	defer c.mu.Unlock()
	var file *struct {
		Models []json.RawMessage `json:"models"`
		More   []json.RawMessage `json:"more"`
		IDs    map[string]string `json:"ids"`
		At     *int64            `json:"at"`
	}
	if err := store.ReadJSON(c.path, &file); err == nil && file != nil {
		ids := make(map[string]string, len(file.IDs))
		keys := slices.Sorted(maps.Keys(file.IDs))
		for _, key := range keys {
			clean := cleanCachedModelName(key)
			if clean == "" || file.IDs[key] == "" {
				continue
			}
			// Prefer an already-clean key when legacy labels clean to the same name.
			if ids[clean] == "" || key == clean {
				ids[clean] = file.IDs[key]
			}
		}
		c.last = Models{Models: cleanCachedModels(file.Models), More: cleanCachedModels(file.More), IDs: ids, At: file.At}
		if c.last.At != nil && *c.last.At == 0 {
			c.last.At = nil
		}
	}
	models := cloneModels(c.last)
	if c.labels != nil {
		models = applyModelLabels(models, c.labels())
	}
	return models
}

func cloneModels(models Models) Models {
	result := Models{Models: slices.Clone(models.Models), More: slices.Clone(models.More), IDs: maps.Clone(models.IDs)}
	if models.At != nil {
		at := *models.At
		result.At = &at
	}
	return result
}

var (
	modelBadge  = regexp.MustCompile(`(?i)(?:preset|recommended|new|beta|\d+(?:\.\d+)?\s*[x×]\s*or more usage)$`)
	modelEffort = regexp.MustCompile(`(?i)^(?:low|medium|high|extra(?: high)?|max|ultracode|xhigh)$`)
)

func cleanCachedModelName(label string) string {
	name := strings.Map(func(r rune) rune {
		switch {
		case jsSpace(r):
			return ' '
		case r >= '\uFF01' && r <= '\uFF5E':
			return r - '\uFF01' + '!'
		case unicode.In(r, unicode.Cc, unicode.Cf, unicode.Co), r > unicode.MaxASCII && unicode.In(r, unicode.So, unicode.Sk):
			return -1
		default:
			return r
		}
	}, label)
	name = strings.Join(strings.Fields(name), " ")
	for range 2 {
		stripped := strings.TrimSpace(modelBadge.ReplaceAllString(name, ""))
		if stripped == "" || stripped == name {
			break
		}
		name = stripped
	}
	if modelEffort.MatchString(name) {
		return ""
	}
	return name
}

func cleanCachedModels(entries []json.RawMessage) []string {
	models := make([]string, 0, len(entries))
	seen := make(map[string]bool, len(entries))
	for _, entry := range entries {
		var name string
		if err := json.Unmarshal(entry, &name); err != nil {
			var model struct{ Name string }
			if err := json.Unmarshal(entry, &model); err != nil {
				continue
			}
			name = model.Name
		}
		name = cleanCachedModelName(name)
		if name != "" && !seen[name] {
			seen[name] = true
			models = append(models, name)
		}
	}
	return models
}

// Save atomically replaces the model catalog while preserving a readable snapshot.
func (c *ModelsCache) Save(models Models) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	if err := store.WriteJSON(c.path, models); err != nil {
		return err
	}
	c.last = cloneModels(models)
	return nil
}

const modelCacheTTL = 10 * time.Minute

var (
	modelDate       = regexp.MustCompile(`-20[0-9]{6}$`)
	modelHint       = regexp.MustCompile(`\s*\[[^\]]*\]$`)
	modelSeparators = regexp.MustCompile(`[\s._]+`)
	versionedModel  = regexp.MustCompile(`^(opus|sonnet|haiku|fable)-([0-9]+(?:-[0-9]+)*)$`)
	explicitModelID = regexp.MustCompile(`^claude-[a-z0-9]+(?:-[a-z0-9]+)*$`)
	legacyModelID   = regexp.MustCompile(`^([0-9]+(?:-[0-9]+)*)-(opus|sonnet|haiku|fable)$`)
)

func modelKey(value string) string {
	key := strings.TrimPrefix(strings.ToLower(cleanCachedModelName(value)), "claude-")
	key = strings.TrimRight(modelSeparators.ReplaceAllString(modelHint.ReplaceAllString(key, ""), "-"), "-")
	key = modelDate.ReplaceAllString(key, "")
	if legacy := legacyModelID.FindStringSubmatch(key); legacy != nil {
		return legacy[2] + "-" + legacy[1]
	}
	return key
}

func modelVersion(key string) []int {
	var version []int
	for _, part := range strings.Split(key, "-")[1:] {
		if value, err := strconv.Atoi(part); err == nil {
			version = append(version, value)
		}
	}
	return version
}

func compareModelVersion(a, b string) int {
	x, y := modelVersion(a), modelVersion(b)
	for i := range max(len(x), len(y)) {
		var v, w int
		if i < len(x) {
			v = x[i]
		}
		if i < len(y) {
			w = y[i]
		}
		if v != w {
			return v - w
		}
	}
	return 0
}

func modelCatalog(ids []string, now time.Time) Models {
	at := now.UnixMilli()
	catalog := Models{Models: []string{}, More: []string{}, IDs: map[string]string{}, At: &at}
	families := map[string][]string{}
	var order []string
	for _, id := range ids {
		if !strings.HasPrefix(id, "claude-") {
			continue
		}
		match := versionedModel.FindStringSubmatch(modelKey(id))
		if match == nil {
			continue
		}
		family := match[1]
		label := strings.ToUpper(family[:1]) + family[1:] + " " + strings.ReplaceAll(match[2], "-", ".")
		if previous := catalog.IDs[label]; previous != "" {
			// Keep an undated alias when both the alias and a dated ID are offered.
			if !modelDate.MatchString(id) && modelDate.MatchString(previous) {
				catalog.IDs[label] = id
			}
			continue
		}
		catalog.IDs[label] = id
		if len(families[family]) == 0 {
			order = append(order, family)
		}
		families[family] = append(families[family], label)
	}
	for _, family := range order {
		labels := families[family]
		slices.SortStableFunc(labels, func(a, b string) int {
			return compareModelVersion(modelKey(b), modelKey(a))
		})
		catalog.Models = append(catalog.Models, labels[0])
		catalog.More = append(catalog.More, labels[1:]...)
	}
	return catalog
}

// cliModelCatalog keeps every resolved CLI model in handshake order.
func cliModelCatalog(ids []string, now time.Time) Models {
	at := now.UnixMilli()
	catalog := Models{Models: []string{}, More: []string{}, IDs: map[string]string{}, At: &at}
	for _, id := range ids {
		label := id
		if match := versionedModel.FindStringSubmatch(modelKey(id)); match != nil {
			family := match[1]
			friendly := strings.ToUpper(family[:1]) + family[1:] + " " + strings.ReplaceAll(match[2], "-", ".")
			if catalog.IDs[friendly] == "" {
				label = friendly
			}
		}
		catalog.Models = append(catalog.Models, label)
		catalog.IDs[label] = id
	}
	return catalog
}

func isModelFamily(value string) bool {
	switch value {
	case "opus", "sonnet", "haiku", "fable":
		return true
	default:
		return false
	}
}

// catalogModel resolves an offered ID or label. Bare families select the newest
// numeric version, including entries from the legacy more list.
func catalogModel(value string, models Models) string {
	if id := models.IDs[value]; id != "" {
		return id
	}
	key := modelKey(value)
	bare := isModelFamily(key)
	var best, bestKey string
	for _, label := range slices.Sorted(maps.Keys(models.IDs)) {
		id := models.IDs[label]
		labelKey, idKey := modelKey(label), modelKey(id)
		if !bare {
			if strings.EqualFold(value, id) {
				return id
			}
			if key == labelKey || key == idKey {
				best = id
			}
			continue
		}
		version := idKey
		if family, _, _ := strings.Cut(version, "-"); family != key {
			version = labelKey
		}
		if family, _, _ := strings.Cut(version, "-"); family == key &&
			(best == "" || compareModelVersion(version, bestKey) > 0) {
			best, bestKey = id, version
		}
	}
	return best
}

// resolveStartModel also accepts explicit IDs and derives a known family's
// versioned ID when the local catalog does not record it.
func resolveStartModel(value string, models Models) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if id := catalogModel(value, models); id != "" {
		return id, nil
	}
	key := modelKey(value)
	if id := strings.ToLower(value); explicitModelID.MatchString(id) {
		return id, nil
	}
	if versionedModel.MatchString(key) {
		return "claude-" + key, nil
	}
	return "", errors.New("BAD_MODEL")
}

// Resolves reports whether a new task could start with this model name or ID.
func (c *ModelsCache) Resolves(model string) bool {
	_, err := resolveStartModel(model, c.Read())
	return err == nil
}

// Names lists the models Claude offers, main ones first.
func (c *ModelsCache) Names() []string {
	models := c.Read()
	return append(append([]string{}, models.Models...), models.More...)
}
