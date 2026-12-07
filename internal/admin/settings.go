package admin

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"unicode/utf8"

	"ccdr/internal/config"
	"ccdr/internal/httpapi"
)

// ErrInvalidSettings means a patch holds a value the admin page may not save.
var ErrInvalidSettings = errors.New("invalid settings")

const (
	maxIdleGateSeconds  = 3600
	maxInstructionsRune = 2000
)

var validEfforts = map[string]bool{"": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// Settings are the live settings the admin page shows.
type Settings struct {
	PublicURL       string                       `json:"publicUrl"`
	IdleGateSeconds int                          `json:"idleGateSeconds"`
	Notifications   httpapi.NotificationSettings `json:"notifications"`
	NewSession      config.NewSessionDefaults    `json:"newSession"`
	Models          []string                     `json:"models"`
}

// NotificationPatch changes only the switches that are present.
type NotificationPatch struct {
	Enabled  *bool `json:"enabled"`
	Awaiting *bool `json:"awaiting"`
	Done     *bool `json:"done"`
}

// SettingsPatch changes only the groups that are present; newSession is replaced whole.
type SettingsPatch struct {
	PublicURL       *string                    `json:"publicUrl"`
	IdleGateSeconds *int                       `json:"idleGateSeconds"`
	Notifications   *NotificationPatch         `json:"notifications"`
	NewSession      *config.NewSessionDefaults `json:"newSession"`
}

type SettingsStore interface {
	Get() Settings
	Save(SettingsPatch) (Settings, error)
}

// NotificationStore is the push service's global switches.
type NotificationStore interface {
	NotificationSettings() httpapi.NotificationSettings
	UpdateNotifications(enabled, awaiting, done *bool) (httpapi.NotificationSettings, error)
}

type settingsStore struct {
	home        string
	runtime     *config.Runtime
	push        NotificationStore
	resolves    func(model string) bool
	models      func() []string
	applyPublic func(publicURL string) // tells pairing links, the host check and push about a new public URL
}

// NewSettingsStore writes settings.json first and changes the live value only after the file is saved.
func NewSettingsStore(home string, runtime *config.Runtime, push NotificationStore, resolves func(string) bool, models func() []string, applyPublic func(string)) SettingsStore {
	return &settingsStore{home: home, runtime: runtime, push: push, resolves: resolves, models: models, applyPublic: applyPublic}
}

func (s *settingsStore) Get() Settings {
	models := s.models()
	if models == nil {
		models = []string{}
	}
	return Settings{
		PublicURL:       s.runtime.PublicURL(),
		IdleGateSeconds: s.runtime.IdleGateSeconds(),
		Notifications:   s.push.NotificationSettings(),
		NewSession:      s.runtime.NewSession(),
		Models:          models,
	}
}

func (s *settingsStore) Save(p SettingsPatch) (Settings, error) {
	if p.IdleGateSeconds != nil && (*p.IdleGateSeconds < 0 || *p.IdleGateSeconds > maxIdleGateSeconds) {
		return s.Get(), ErrInvalidSettings
	}
	var publicURL string
	if p.PublicURL != nil {
		normalized, err := config.NormalizePublicURL(*p.PublicURL)
		if err != nil {
			return s.Get(), ErrInvalidSettings
		}
		publicURL = normalized
	}
	if n := p.NewSession; n != nil {
		n.Model = strings.TrimSpace(n.Model)
		n.Effort = strings.ToLower(strings.TrimSpace(n.Effort))
		n.Instructions = strings.TrimSpace(n.Instructions)
		if !validEfforts[n.Effort] || utf8.RuneCountInString(n.Instructions) > maxInstructionsRune ||
			(n.Model != "" && !s.resolves(n.Model)) {
			return s.Get(), ErrInvalidSettings
		}
	}

	file := map[string]any{}
	if p.IdleGateSeconds != nil {
		file["idleGateSeconds"] = *p.IdleGateSeconds
	}
	if p.NewSession != nil {
		file["newSession"] = *p.NewSession
	}
	if len(file) > 0 {
		if err := config.SaveSettings(s.home, file); err != nil {
			return s.Get(), err
		}
		if p.IdleGateSeconds != nil {
			s.runtime.SetIdleGateSeconds(*p.IdleGateSeconds)
		}
		if p.NewSession != nil {
			s.runtime.SetNewSession(*p.NewSession)
		}
	}
	if p.PublicURL != nil {
		if err := config.SavePublicURL(s.home, publicURL); err != nil {
			return s.Get(), err
		}
		s.runtime.SetPublicURL(publicURL)
		if s.applyPublic != nil {
			s.applyPublic(publicURL)
		}
	}
	if n := p.Notifications; n != nil {
		if _, err := s.push.UpdateNotifications(n.Enabled, n.Awaiting, n.Done); err != nil {
			return s.Get(), err
		}
	}
	return s.Get(), nil
}

func saveSettings(w http.ResponseWriter, r *http.Request, store SettingsStore) {
	var patch SettingsPatch
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&patch); err != nil || decoder.Decode(new(any)) != io.EOF {
		adminError(w, http.StatusBadRequest, "INVALID_SETTINGS")
		return
	}
	saved, err := store.Save(patch)
	switch {
	case errors.Is(err, ErrInvalidSettings):
		adminError(w, http.StatusBadRequest, "INVALID_SETTINGS")
	case err != nil:
		log.Printf("save settings: %v", err)
		adminError(w, http.StatusInternalServerError, "SETTINGS_NOT_SAVED")
	default:
		writeSettings(w, saved)
	}
}

func writeSettings(w http.ResponseWriter, s Settings) {
	writeJSON(w, struct {
		OK bool `json:"ok"`
		Settings
	}{true, s})
}
