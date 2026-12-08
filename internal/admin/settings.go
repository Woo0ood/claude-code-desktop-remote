package admin

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"ccdr/internal/config"
	"ccdr/internal/httpapi"
	"ccdr/internal/platform"
)

// ErrInvalidSettings means a patch holds a value the admin page may not save.
var ErrInvalidSettings = errors.New("invalid settings")
var errCLICommandUnavailable = errors.New("configured Claude Code command is unavailable")
var errCLICommandLocked = errors.New("Claude Code command is set by CCDR_CLAUDE_COMMAND")

const (
	maxIdleGateSeconds  = 3600
	maxInstructionsRune = 2000
)

var validEfforts = map[string]bool{"": true, "low": true, "medium": true, "high": true, "xhigh": true, "max": true}

// Settings are the live settings the admin page shows.
type Settings struct {
	SettingsPath     string                       `json:"settingsPath"`
	PublicURL        string                       `json:"publicUrl"`
	IdleGateSeconds  int                          `json:"idleGateSeconds"`
	Notifications    httpapi.NotificationSettings `json:"notifications"`
	NewSession       config.NewSessionDefaults    `json:"newSession"`
	Models           []string                     `json:"models"`
	CLI              config.CLISettings           `json:"cli"`
	CLICommandLocked bool                         `json:"cliCommandLocked"`
}

// NotificationPatch changes only the switches that are present.
type NotificationPatch struct {
	Enabled  *bool `json:"enabled"`
	Awaiting *bool `json:"awaiting"`
	Done     *bool `json:"done"`
}

type CLIPatch struct {
	Command           *string `json:"command"`
	IdleMinutes       *int    `json:"idleMinutes"`
	ImportSDKSessions *bool   `json:"importSdkSessions"`
}

// SettingsPatch changes only the groups that are present; newSession is replaced whole.
type SettingsPatch struct {
	PublicURL       *string                    `json:"publicUrl"`
	IdleGateSeconds *int                       `json:"idleGateSeconds"`
	Notifications   *NotificationPatch         `json:"notifications"`
	NewSession      *config.NewSessionDefaults `json:"newSession"`
	CLI             *CLIPatch                  `json:"cli"`
}

type SettingsStore interface {
	Get() Settings
	Save(context.Context, SettingsPatch) (Settings, error)
}

// NotificationStore is the push service's global switches.
type NotificationStore interface {
	NotificationSettings() httpapi.NotificationSettings
	UpdateNotifications(enabled, awaiting, done *bool) (httpapi.NotificationSettings, error)
}

type settingsStore struct {
	home             string
	runtime          *config.Runtime
	push             NotificationStore
	resolves         func(model string) bool
	models           func() []string
	applyPublic      func(publicURL string) // tells pairing links, the host check and push about a new public URL
	cliCommandLocked bool
	probeCLI         func(context.Context, string) (string, error)
}

// NewSettingsStore writes settings.json first and changes the live value only after the file is saved.
func NewSettingsStore(cfg *config.Config, runtime *config.Runtime, push NotificationStore, resolves func(string) bool, models func() []string, applyPublic func(string), probeCLI func(context.Context, string) (string, error)) SettingsStore {
	return &settingsStore{home: cfg.Home, runtime: runtime, push: push, resolves: resolves, models: models, applyPublic: applyPublic,
		cliCommandLocked: cfg.CLICommandLocked, probeCLI: probeCLI}
}

func (s *settingsStore) Get() Settings {
	models := s.models()
	if models == nil {
		models = []string{}
	}
	return Settings{
		SettingsPath:     displaySettingsPath(s.home),
		PublicURL:        s.runtime.PublicURL(),
		IdleGateSeconds:  s.runtime.IdleGateSeconds(),
		Notifications:    s.push.NotificationSettings(),
		NewSession:       s.runtime.NewSession(),
		Models:           models,
		CLI:              s.runtime.CLI(),
		CLICommandLocked: s.cliCommandLocked,
	}
}

func displaySettingsPath(dataDir string) string {
	path := config.SettingsPath(dataDir)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	if home := platform.HomeDir(); filepath.IsAbs(home) {
		if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
			return filepath.Join("~", rel)
		}
	}
	return path
}

func (s *settingsStore) Save(ctx context.Context, p SettingsPatch) (Settings, error) {
	if p.IdleGateSeconds != nil && (*p.IdleGateSeconds < 0 || *p.IdleGateSeconds > maxIdleGateSeconds) {
		return Settings{}, ErrInvalidSettings
	}
	var publicURL *string
	if p.PublicURL != nil {
		normalized, err := config.NormalizePublicURL(*p.PublicURL)
		if err != nil {
			return Settings{}, ErrInvalidSettings
		}
		publicURL = &normalized
	}
	if n := p.NewSession; n != nil {
		n.Model = strings.TrimSpace(n.Model)
		n.Effort = strings.ToLower(strings.TrimSpace(n.Effort))
		n.Instructions = strings.TrimSpace(n.Instructions)
		if !validEfforts[n.Effort] || utf8.RuneCountInString(n.Instructions) > maxInstructionsRune ||
			(n.Model != "" && !s.resolves(n.Model)) {
			return Settings{}, ErrInvalidSettings
		}
	}

	cli := s.runtime.CLI()
	cliFile := map[string]any{}
	if patch := p.CLI; patch != nil {
		if patch.IdleMinutes != nil {
			if !config.ValidCLIIdleMinutes(*patch.IdleMinutes) {
				return Settings{}, ErrInvalidSettings
			}
			cli.IdleMinutes = *patch.IdleMinutes
			cliFile["idleMinutes"] = cli.IdleMinutes
		}
		if patch.Command != nil {
			if s.cliCommandLocked {
				return Settings{}, errCLICommandLocked
			}
			cli.Command = strings.TrimSpace(*patch.Command)
			if cli.Command == "" || strings.ContainsRune(cli.Command, 0) {
				return Settings{}, errCLICommandUnavailable
			}
			if _, err := checkCLIVersion(ctx, s.probeCLI, cli.Command); err != nil {
				return Settings{}, errCLICommandUnavailable
			}
			cliFile["command"] = cli.Command
		}
		if patch.ImportSDKSessions != nil {
			cli.ImportSDKSessions = *patch.ImportSDKSessions
			cliFile["importSdkSessions"] = cli.ImportSDKSessions
		}
	}

	file := map[string]any{}
	if p.IdleGateSeconds != nil {
		file["idleGateSeconds"] = *p.IdleGateSeconds
	}
	if p.NewSession != nil {
		file["newSession"] = *p.NewSession
	}
	if err := ctx.Err(); err != nil {
		return Settings{}, err
	}
	if err := config.SaveAdminSettings(s.home, file, publicURL, cliFile); err != nil {
		return Settings{}, err
	}
	if p.IdleGateSeconds != nil {
		s.runtime.SetIdleGateSeconds(*p.IdleGateSeconds)
	}
	if p.NewSession != nil {
		s.runtime.SetNewSession(*p.NewSession)
	}
	if len(cliFile) != 0 {
		s.runtime.SetCLI(cli)
	}
	if publicURL != nil {
		s.runtime.SetPublicURL(*publicURL)
		if s.applyPublic != nil {
			s.applyPublic(*publicURL)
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
	saved, err := store.Save(r.Context(), patch)
	switch {
	case errors.Is(err, errCLICommandUnavailable):
		adminError(w, http.StatusBadRequest, "CLI_COMMAND_UNAVAILABLE")
	case errors.Is(err, errCLICommandLocked):
		adminError(w, http.StatusConflict, "CLI_COMMAND_LOCKED")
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
